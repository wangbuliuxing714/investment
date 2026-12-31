package main

import (
	"context"
	"errors"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"math"
)

func registerModels(s *mcp.Server, f *feeds) {
	expose(s, "estimate_position", "离线估算 USDT 逐仓单向仓位，含双边手续费、资金费。"+
		"缺少核实的维持保证金档位时不输出强平价。", estimate)
	expose(s, "get_price_history", "最近1–250个美股完整交易日的开高低收及成交量，按美东日期。", f.history)
	expose(s, "backtest_price_move", "回测股票单日涨跌达到阈值后，未来N个交易日收盘收益和触价情况。", f.backtest)
	expose(s, "get_target_history", "历史目标价、机构、评级调整以及每个已观察满一年的目标是否触及。"+
		"只统计可见样本，非全市场命中率。", f.targets)
}

func round(n float64, places int) float64 {
	scale := math.Pow10(places)
	return math.Round(n*scale) / scale
}

type marginCase struct {
	Margin    float64   `json:"marginUSDT" jsonschema:"初始逐仓保证金"`
	Leverage  float64   `json:"leverage"`
	Side      string    `json:"side" jsonschema:"long 或 short"`
	Entry     float64   `json:"entry"`
	Targets   []float64 `json:"targets" jsonschema:"1–30个目标价"`
	MMR       *float64  `json:"maintenancePct,omitempty" jsonschema:"核实的强平档位费率，填2表示2%，未知省略"`
	Deduction float64   `json:"maintenanceAmountUSDT,omitempty" jsonschema:"该档速算扣除额，首档通常为0"`
	FeeBps    float64   `json:"feeBps,omitempty" jsonschema:"开仓和平仓各自的手续费基点，5代表0.05%，未填按0"`
	Funding   float64   `json:"fundingPaidUSDT,omitempty" jsonschema:"累计已付资金费，负数表示已收，未填按0"`
}

func (q marginCase) validate() error {
	if q.Side != "long" && q.Side != "short" {
		return errors.New("side 必须是 long 或 short")
	}
	if q.Margin <= 0 || q.Margin > 1e12 || q.Leverage < 1 || q.Leverage > 250 || !validPrice(q.Entry) {
		return errors.New("核实保证金、杠杆和开仓价")
	}
	return q.validateScenarios()
}

func (q marginCase) validateScenarios() error {
	if len(q.Targets) < 1 || len(q.Targets) > 30 {
		return errors.New("请输入1–30个目标价")
	}
	for _, t := range q.Targets {
		if !validPrice(t) {
			return errors.New("目标价必须大于0并在合理范围内")
		}
	}
	return q.validateFees()
}

func (q marginCase) validateFees() error {
	if q.FeeBps < 0 || q.FeeBps > 100 || math.Abs(q.Funding) > 1e12 {
		return errors.New("费用不合法")
	}
	if q.Deduction < 0 || q.MMR == nil && q.Deduction != 0 {
		return errors.New("扣除额与费率不一致")
	}
	if q.MMR != nil && !validRate(*q.MMR) {
		return errors.New("维持保证金率按百分数填写，须在0和100之间")
	}
	return nil
}
func validRate(r float64) bool  { return r > 0 && r < 100 }
func validPrice(x float64) bool { return x >= 1e-10 && x <= 1e12 }

func (q marginCase) liquidation(qty, margin float64) (*float64, error) {
	if q.MMR == nil {
		return nil, nil
	}
	rate := *q.MMR / 100
	// At liquidation, margin + signedQty*(mark-entry) = absQty*mark*rate - deduction.
	px := (qty*q.Entry - margin - q.Deduction) / (qty - math.Abs(qty)*rate)
	if px <= 0 && qty > 0 {
		return nil, nil
	}
	if q.Deduction > math.Abs(qty)*px*rate || qty*(px-q.Entry) >= 0 {
		return nil, errors.New("按输入档位计算的维持保证金不合理或已触发强平，请核实档位")
	}
	return &px, nil
}

func estimate(_ context.Context, q marginCase) (object, error) {
	if err := q.validate(); err != nil {
		return nil, err
	}
	value := q.Margin * q.Leverage
	qty := value / q.Entry
	if q.Side == "short" {
		qty = -qty
	}
	rate := q.FeeBps / 10000
	balance := q.Margin - value*rate - q.Funding
	if balance <= 0 {
		return nil, errors.New("扣费后已无可用保证金")
	}
	liq, err := q.liquidation(qty, balance)
	if err != nil {
		return nil, err
	}
	scenarios := []object{}
	for _, px := range q.Targets {
		gross := (px - q.Entry) * qty
		fee := (value + px*math.Abs(qty)) * rate
		row := object{"target": px, "changePct": round((px/q.Entry-1)*100, 4), "grossPnlUSDT": round(gross, 4)}
		if liq != nil && (px-*liq)*qty <= 0 || balance+gross <= 0 {
			row["warning"] = "按目标作为标记价已触及估算强平线或耗尽保证金，不假设能持仓到此价"
		} else {
			net := gross - fee - q.Funding
			row["feesUSDT"], row["netPnlUSDT"] = round(fee, 4), round(net, 4)
			row["equityUSDT"], row["returnPct"] = round(q.Margin+net, 4), round(net/q.Margin*100, 4)
		}
		scenarios = append(scenarios, row)
	}
	if liq != nil {
		*liq = round(*liq, 8)
	}
	return object{"input": q, "notionalUSDT": value, "quantity": math.Abs(qty), "estimatedLiquidation": liq,
		"scenarios": scenarios, "note": "单向逐仓理论数量，开仓费和已付资金费从保证金扣除。不含滑点和交易步长。" +
			"未给费率或没有正的强平价时留空。强平看标记价，跨档须重算，不用于全仓。"}, nil
}
