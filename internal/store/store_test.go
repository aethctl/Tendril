package store

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func TestCacheBoundAndKV(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.MaxCacheBytes = 1000
	for i := 0; i < 20; i++ {
		body := make([]byte, 100)
		if err := s.CachePut(ctx, fmt.Sprint("k", i), CacheEntry{ETag: "e", Body: body, Fetched: time.Unix(int64(1000+i), 0)}); err != nil {
			t.Fatal(err)
		}
	}
	if _, ok := s.CacheGet(ctx, "k0"); ok {
		t.Fatal("oldest entry should be trimmed")
	}
	if e, ok := s.CacheGet(ctx, "k19"); !ok || e.ETag != "e" {
		t.Fatal("newest entry missing")
	}
	if err := s.CacheClear(ctx); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.CacheGet(ctx, "k19"); ok {
		t.Fatal("clear left entries")
	}
	s.Set(ctx, "a", "1")
	if v, _ := s.Get(ctx, "a"); v != "1" {
		t.Fatal(v)
	}
}

func TestReposOrdering(t *testing.T) {
	ctx := context.Background()
	s, err := Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.AddLocal(ctx, "/a", "")
	s.TouchLocal(ctx, "/b", "o/b")
	s.SetLocalFavourite(ctx, "/a", true)
	list, _ := s.LocalRepos(ctx)
	if len(list) != 2 || list[0].Path != "/a" || !list[0].Favourite || list[1].Slug != "o/b" {
		t.Fatalf("%+v", list)
	}
	s.SetRemoteFavourite(ctx, "x/y", true)
	s.TouchRemote(ctx, "x/y")
	rs, _ := s.RemoteRepos(ctx)
	if len(rs) != 1 || !rs[0].Favourite || rs[0].Opened.IsZero() {
		t.Fatalf("%+v", rs)
	}
}
