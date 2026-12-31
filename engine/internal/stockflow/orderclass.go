package stockflow

import (
	"context"
	"encoding/json"
	"net/http"
)

const orderClassURL = "https://fapi.coinglass.com/stocks/api/v2/orderclass/history/"

type classifiedOrder struct {
	Symbol, TradeDate                 string
	ClosePrice                        float64
	TotalBuyAmount, TotalSellAmount   *float64
	LargeBuyAmount, LargeSellAmount   *float64
	MediumBuyAmount, MediumSellAmount *float64
	SmallBuyAmount, SmallSellAmount   *float64
}

func (c *Client) orderClasses(ctx context.Context, symbol string) ([]tradeDay, error) {
	endpoint := orderClassURL + symbol + "?symbol=" + symbol + "&days=60"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "InvestmentDesk/1.0 (stock research)")
	raw, _, err := c.read(req)
	if err != nil {
		return nil, err
	}
	return parseOrderClasses(raw, symbol)
}

func parseOrderClasses(body []byte, symbol string) ([]tradeDay, error) {
	var data struct {
		Code *int
		Data []classifiedOrder
	}
	if json.Unmarshal(body, &data) != nil || data.Code == nil || *data.Code != 0 {
		return nil, invalid
	}
	if len(data.Data) == 0 || len(data.Data) > maxLimit {
		return nil, invalid
	}
	return orderedDays(data.Data, symbol)
}

func orderedDays(rows []classifiedOrder, symbol string) ([]tradeDay, error) {
	days := make([]tradeDay, len(rows))
	for i, row := range rows {
		if row.Symbol != symbol || row.ClosePrice <= 0 || row.ClosePrice > 1e9 {
			return nil, invalid
		}
		if i > 0 && row.TradeDate >= rows[i-1].TradeDate {
			return nil, invalid
		}
		day := tradeDay{Date: row.TradeDate, ClosePrice: row.ClosePrice,
			amounts: measured(row.TotalBuyAmount, row.TotalSellAmount),
			L:       measured(row.LargeBuyAmount, row.LargeSellAmount),
			M:       measured(row.MediumBuyAmount, row.MediumSellAmount),
			S:       measured(row.SmallBuyAmount, row.SmallSellAmount)}
		if !day.valid() {
			return nil, invalid
		}
		days[len(days)-1-i] = day
	}
	return days, nil
}

func measured(buy, sell *float64) amounts {
	if buy == nil || sell == nil {
		return amounts{}
	}
	delta := *buy - *sell
	return amounts{Buy: buy, Sell: sell, Net: &delta}
}
