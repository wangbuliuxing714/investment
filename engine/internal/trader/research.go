package trader

import (
	"context"
	"encoding/json"
	"errors"

	"desk/internal/agenttools"
)

func (a *agentState) research(ctx context.Context, call toolCall) string {
	if err := agenttools.ValidateNative(call.Name, call.Args); err != nil {
		return researchError(err)
	}
	s := a.service
	if s != nil {
		switch {
		case call.Name == "websearch" && s.search != nil:
			return queryPublic(ctx, call.Args, s.search.Query)
		case call.Name == "get_stock_flow" && s.stocks != nil:
			return queryPublic(ctx, call.Args, s.stocks.Query)
		case call.Name == "get_etf_flow" && s.etf != nil:
			return queryPublic(ctx, call.Args, s.etf.Query)
		}
	}
	return researchError(errors.New("公开数据服务尚未启动"))
}

func queryPublic[Q, R any](ctx context.Context, args string, query func(context.Context, Q) (R, error)) string {
	var q Q
	if err := json.Unmarshal([]byte(args), &q); err != nil {
		return researchError(err)
	}
	result, err := query(ctx, q)
	if err != nil {
		return researchError(err)
	}
	data, err := json.Marshal(result)
	if err != nil {
		return researchError(err)
	}
	return string(data)
}

func researchError(err error) string {
	data, _ := json.Marshal(map[string]string{"status": "unavailable", "error": err.Error()})
	return string(data)
}
