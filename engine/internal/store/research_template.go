package store

import (
	"strings"

	"desk/internal/prompts"
)

const researchScope = "可查本地历史、ETF 申赎、美股个股资金流和公开网页，使用文件工具，持续运行可以 wait。"

// Upgrade the two unedited built-in templates only. Preserve user restrictions and custom text.
func (s *Store) upgradeResearchTemplate() error {
	cfg, err := s.Prompts()
	if err != nil {
		return err
	}
	normalize := func(v string) string { return strings.TrimSpace(strings.ReplaceAll(v, "\r\n", "\n")) }
	saved := normalize(cfg["optimization"])
	current := normalize(prompts.ResearchDefault)
	if current == saved {
		return nil
	}
	for _, scope := range []string{
		"只使用本地历史行情与文件工具；持续运行可以 wait。",
		"只使用本地历史行情、公开 ETF 资金流和文件工具，持续运行可以 wait。",
	} {
		if saved == strings.Replace(current, researchScope, scope, 1) {
			cfg["optimization"] = prompts.ResearchDefault
			return s.SavePrompts(cfg)
		}
	}
	return nil
}
