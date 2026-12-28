package etfflow

import (
	"strings"
	"testing"
)

func TestEquitySelection(t *testing.T) {
	cases := []struct {
		key, fund, want string
		monthly         bool
	}{
		{"海力士", "", "SKHU", false}, {"000660.KS", "", "SKHU", false},
		{"特斯拉", "", "TSLL", false}, {"MU", "", "MULL", true},
		{"闪迪", "", "SNDU", true}, {"英伟达", "", "NVDL", true},
		{"nvda", "nvdu", "NVDU", false}, {"NVDU", "", "NVDU", false},
	}
	for _, tc := range cases {
		s, err := lookup(tc.key, tc.fund)
		if err != nil || s.fund != tc.want || s.monthly != tc.monthly {
			t.Fatal(tc, s, err)
		}
	}
	if _, err := lookup("NVDA", "TSLL"); err == nil {
		t.Fatal("mixed tickers")
	}
}

const flowChart = `<title>TSLL Fund</title>Price through Jan 3, 2027 · Flows through Jan 2, 2027.
<figure data-chart="daily-net-flows-1m"><table><tbody>
<tr><th>Dec 31</th><td>−$12.5M</td></tr>
<tr><th>Jan 2</th><td>$300K</td></tr>
</tbody></table></figure>`

func TestDailyChart(t *testing.T) {
	data, err := dailyChart("TSLL", []byte(flowChart))
	if err != nil {
		t.Fatal(err)
	}
	rows := data["TSLL"]
	if len(rows) != 2 || rows[0].Date != "2026-12-31" || *rows[0].Net != -12500000 ||
		rows[1].Date != "2027-01-02" || *rows[1].Net != 300000 {
		t.Fatal(rows)
	}
	for _, bad := range []string{
		strings.Replace(flowChart, "TSLL", "NVDU", 1),
		strings.Replace(flowChart, "Jan 2,", "Jan 3,", 1),
		strings.Replace(flowChart, "daily-net-flows", "weekly-net-flows", 1),
	} {
		if _, err := dailyChart("TSLL", []byte(bad)); err == nil {
			t.Fatal("source mismatch")
		}
	}
}

func TestRollingDates(t *testing.T) {
	old := []Observation{{Date: "2026-12-21"}, {Date: "2026-12-22"}}
	fresh := []Observation{{Date: "2026-12-22", Filed: "revised"}, {Date: "2026-12-23"}}
	merged := mergeDays(old, fresh)
	if len(merged) != 3 || merged[0].Date != "2026-12-21" || merged[1].Filed != "revised" {
		t.Fatal(merged)
	}
}
