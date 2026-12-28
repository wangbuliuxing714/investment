//go:build etflive

package trader

import (
	"desk/internal/store"
	"path/filepath"
	"testing"
)

func TestETFLive(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "etf.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := New(db, nil)
	s.conversation.Mode = "optimization"
	a := &agentState{service: s}
	for _, symbol := range []string{"BTC", "ETH", "Claude", "英伟达", "NVDU", "海力士", "美光", "闪迪", "特斯拉"} {
		t.Run(symbol, func(t *testing.T) {
			args := `{"symbol":"` + symbol + `","limit":3}`
			r := queryETF(t, a, args)
			if r.Cached || len(r.Rows) != 3 {
				t.Fatalf("%+v", r)
			}
			row := r.Rows[2]
			if row.Net == nil {
				t.Fatal(row)
			}
			t.Log(r.Fund, r.Frequency, r.Latest, row.Filed, *row.Net, r.Status)
			if !queryETF(t, a, args).Cached {
				t.Fatal("missing cache")
			}
		})
	}
}
