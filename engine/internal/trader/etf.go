package trader

import (
	"context"
	"encoding/json"
	"errors"

	"desk/internal/agenttools"
	"desk/internal/etfflow"
)

func (a *agentState) etfFlow(ctx context.Context, args string) string {
	var q etfflow.Request
	err := agenttools.ValidateNative("get_etf_flow", args)
	if err == nil {
		err = json.Unmarshal([]byte(args), &q)
	}
	if err == nil && (a.service == nil || a.service.etf == nil) {
		err = errors.New("ETF 服务尚未启动")
	}
	var result etfflow.Result
	if err == nil {
		result, err = a.service.etf.Query(ctx, q)
	}
	if err == nil {
		var data []byte
		data, err = json.Marshal(result)
		if err == nil {
			return string(data)
		}
	}
	data, _ := json.Marshal(map[string]string{"status": "unavailable", "error": err.Error()})
	return string(data)
}
