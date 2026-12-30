package store

import (
	"desk/internal/prompts"
	"path/filepath"
	"strings"
	"testing"
)

func TestResearchUpgradePreservesCustomInstructions(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "desk.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	cfg, err := s.Prompts()
	if err != nil {
		t.Fatal(err)
	}
	legacy := strings.Replace(prompts.ResearchDefault, researchScope, "只使用本地历史行情与文件工具；持续运行可以 wait。", 1)
	etf := strings.Replace(prompts.ResearchDefault, researchScope,
		"只使用本地历史行情、公开 ETF 资金流和文件工具，持续运行可以 wait。", 1)
	if legacy == prompts.ResearchDefault {
		t.Fatal("test template needs updating")
	}
	for _, original := range []string{legacy, etf, legacy + "请保留我的规则", etf + "自定义"} {
		cfg["optimization"] = original
		if err := s.SavePrompts(cfg); err != nil {
			t.Fatal(err)
		}
		if err := s.upgradeResearchTemplate(); err != nil {
			t.Fatal(err)
		}
		next, err := s.Prompts()
		expected := original
		if original == legacy || original == etf {
			expected = prompts.ResearchDefault
		}
		if err != nil || next["optimization"] != expected {
			t.Fatal("unexpected template change", err)
		}
	}
}
