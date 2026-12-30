//go:build researchlive

package websearch

import (
	"context"
	"testing"
)

func TestPublicSearch(t *testing.T) {
	c := New()
	req := Request{Query: "英伟达 NVIDIA 季度财报 investor relations", NumResults: 3}
	r, err := c.Query(context.Background(), req)
	if err != nil || len(r.Results) < 2 || len(r.Results) > 3 || r.Cached {
		t.Fatal(r.Status, len(r.Results), err)
	}
	for _, h := range r.Results {
		if h.Title == "" || !publicLink(h.URL) {
			t.Fatal("missing public source")
		}
		t.Log(h.URL, h.Published, len(h.Snippet))
	}
	if second, err := c.Query(context.Background(), req); err != nil || !second.Cached {
		t.Fatal("cache miss", err)
	}
}
