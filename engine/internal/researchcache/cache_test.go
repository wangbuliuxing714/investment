package researchcache

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestBoundedAndCancelled(t *testing.T) {
	cache := New[int, int](2, time.Minute)
	ctx := context.Background()
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	fetch := func(_ context.Context, key int) (int, error) {
		if key == 1 {
			close(entered)
			<-release
		}
		return key, nil
	}
	go func() {
		defer close(done)
		if _, _, err := cache.Get(ctx, 1, fetch); err != nil {
			t.Error(err)
		}
	}()
	<-entered
	for i := 2; i <= 102; i++ {
		n, cached, err := cache.Get(ctx, i, fetch)
		if err != nil || n != i || cached {
			t.Fatal(i, err)
		}
	}
	wait, cancel := context.WithTimeout(ctx, 15*time.Millisecond)
	defer cancel()
	if _, _, err := cache.Get(wait, 1, fetch); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	close(release)
	<-done
	if n, hit, err := cache.Get(ctx, 1, fetch); n != 1 || !hit || err != nil {
		t.Fatal(n, hit, err)
	}
	if len(cache.entries) != 2 {
		t.Fatal("cache exceeded bound")
	}
}

func TestRefetchAfterExpiry(t *testing.T) {
	c := New[int, int](1, time.Minute)
	calls := 0
	fetch := func(context.Context, int) (int, error) { calls++; return calls, nil }
	if _, _, err := c.Get(context.Background(), 1, fetch); err != nil {
		t.Fatal(err)
	}
	c.entries[1].expires = time.Now().Add(-time.Second)
	if n, hit, err := c.Get(context.Background(), 1, fetch); err != nil || hit || n != 2 {
		t.Fatal(n, hit, err)
	}
}
