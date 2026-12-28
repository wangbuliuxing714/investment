package store

import (
	"desk/internal/prompts"
	"path/filepath"
	"strings"
	"testing"
)

func TestETFUpgradePreservesCustomInstructions(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "desk.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	cfg, err := s.Prompts()
	if err != nil {
		t.Fatal(err)
	}
	legacy := strings.Replace(prompts.ResearchDefault, "本地历史行情、公开 ETF 资金流和文件工具，",
		"本地历史行情与文件工具；", 1)
	if legacy == prompts.ResearchDefault {
		t.Fatal("test template needs updating")
	}
	for _, original := range []string{legacy, legacy + "请保留我的规则"} {
		cfg["optimization"] = original
		if err := s.SavePrompts(cfg); err != nil {
			t.Fatal(err)
		}
		if err := s.upgradeETFResearch(); err != nil {
			t.Fatal(err)
		}
		next, err := s.Prompts()
		expected := original
		if original == legacy {
			expected = prompts.ResearchDefault
		}
		if err != nil || next["optimization"] != expected {
			t.Fatal("unexpected template change", err)
		}
	}
}
