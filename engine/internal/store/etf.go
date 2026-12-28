package store

import (
	"database/sql"
	"desk/internal/prompts"
	"strings"
)

// Only replace the unchanged original template, preserving any user edits.
func (s *Store) upgradeETFResearch() error {
	cfg, err := s.Prompts()
	if err != nil {
		return err
	}
	const current = "只使用本地历史行情、公开 ETF 资金流和文件工具，持续运行可以 wait。"
	const legacy = "只使用本地历史行情与文件工具；持续运行可以 wait。"
	old := strings.Replace(prompts.ResearchDefault, current, legacy, 1)
	normalize := func(v string) string { return strings.TrimSpace(strings.ReplaceAll(v, "\r\n", "\n")) }
	if old == prompts.ResearchDefault || normalize(cfg["optimization"]) != normalize(old) {
		return nil
	}
	cfg["optimization"] = prompts.ResearchDefault
	return s.SavePrompts(cfg)
}

func (s *Store) ETFSnapshot(symbol string) (string, error) {
	var data string
	err := s.db.QueryRow("SELECT value FROM settings WHERE key = ?", "etf_flow_v1_"+symbol).Scan(&data)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return data, err
}

func (s *Store) SaveETFSnapshot(symbol, data string) error {
	return s.setSetting("etf_flow_v1_"+symbol, data)
}
