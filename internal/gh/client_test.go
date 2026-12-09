package gh

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aethctl/tendril/internal/store"
)

type fakeTokens struct {
	token  string
	forgot atomic.Int32
}

func (f *fakeTokens) Token(context.Context) (string, error) { return f.token, nil }
func (f *fakeTokens) Forget()                               { f.forgot.Add(1) }

func newTest(t *testing.T, h http.HandlerFunc) (*Client, *fakeTokens) {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	st, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	tk := &fakeTokens{token: "secret-token"}
	c := New(tk, st, "Tendril-test")
	c.Base = srv.URL
	c.Sleep = func(context.Context, time.Duration) error { return nil }
	return c, tk
}

func rateHeaders(w http.ResponseWriter, remaining int) {
	w.Header().Set("X-RateLimit-Limit", "5000")
	w.Header().Set("X-RateLimit-Remaining", strconv.Itoa(remaining))
	w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10))
	w.Header().Set("X-RateLimit-Resource", "core")
}

func TestConditionalRequests(t *testing.T) {
	var hits, notModified atomic.Int32
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.Header.Get("Authorization") != "Bearer secret-token" {
			t.Errorf("missing auth")
		}
		rateHeaders(w, 4999)
		if r.Header.Get("If-None-Match") == `"v1"` {
			notModified.Add(1)
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"v1"`)
		fmt.Fprint(w, `{"login":"octo"}`)
	})
	ctx := context.Background()
	u, err := c.Viewer(ctx)
	if err != nil || u.Login != "octo" {
		t.Fatal(u, err)
	}
	var again User
	resp, err := c.Get(ctx, "user", &again)
	if err != nil || again.Login != "octo" || !resp.Cached {
		t.Fatalf("second read: %+v %v", resp, err)
	}
	if notModified.Load() != 1 {
		t.Fatal("expected a 304 on the second request")
	}
	if r := c.Rate(); !r.Known || r.Remaining != 4999 {
		t.Fatalf("rate %+v", r)
	}
}

func TestCacheIsPerAccount(t *testing.T) {
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("If-None-Match") != "" {
			t.Errorf("account b must not reuse account a's etag")
		}
		w.Header().Set("ETag", `"x"`)
		fmt.Fprint(w, `{"login":"a"}`)
	})
	c.SetAccount("a")
	c.Viewer(context.Background())
	c.SetAccount("b")
	c.Viewer(context.Background())
}

func TestPagination(t *testing.T) {
	var srvURL string
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		if page == 0 {
			page = 1
		}
		if page < 3 {
			w.Header().Set("Link", fmt.Sprintf(`<%s/user/repos?page=%d>; rel="next", <%s/user/repos?page=3>; rel="last"`, srvURL, page+1, srvURL))
		}
		fmt.Fprintf(w, `[{"full_name":"o/r%d"},{"full_name":"o/s%d"}]`, page, page)
	})
	srvURL = c.Base
	repos, _, err := c.Repos(context.Background(), 0)
	if err != nil || len(repos) != 6 || repos[5].FullName != "o/s3" {
		t.Fatalf("%v %v", repos, err)
	}
	repos, _, _ = c.Repos(context.Background(), 2)
	if len(repos) != 4 {
		t.Fatalf("page cap: %d", len(repos))
	}
}

func TestUnauthorizedForgetsToken(t *testing.T) {
	c, tk := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, `{"message":"Bad credentials"}`)
	})
	_, err := c.Viewer(context.Background())
	if !errors.Is(err, ErrUnauthorized) || tk.forgot.Load() != 1 {
		t.Fatal(err)
	}
}

func TestPrimaryRateLimit(t *testing.T) {
	var hits atomic.Int32
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		rateHeaders(w, 0)
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, `{"message":"API rate limit exceeded"}`)
	})
	_, err := c.Viewer(context.Background())
	var rl *RateLimitError
	if !errors.As(err, &rl) || rl.Secondary {
		t.Fatalf("want primary limit, got %v", err)
	}
	// the next call is refused without contacting GitHub
	c.Viewer(context.Background())
	if hits.Load() != 1 {
		t.Fatalf("spent limit should stop requests, hits %d", hits.Load())
	}
}

func TestSecondaryLimitRetries(t *testing.T) {
	var hits atomic.Int32
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 1 {
			w.Header().Set("Retry-After", "2")
			w.WriteHeader(http.StatusForbidden)
			return
		}
		fmt.Fprint(w, `{"login":"octo"}`)
	})
	var waited time.Duration
	c.Sleep = func(_ context.Context, d time.Duration) error { waited += d; return nil }
	u, err := c.Viewer(context.Background())
	if err != nil || u.Login != "octo" || waited < time.Second {
		t.Fatal(u, err, waited)
	}
}

func TestServerErrorBackoff(t *testing.T) {
	var hits atomic.Int32
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) < 3 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		fmt.Fprint(w, `{"login":"octo"}`)
	})
	if _, err := c.Viewer(context.Background()); err != nil || hits.Load() != 3 {
		t.Fatal(err, hits.Load())
	}
}

func TestMutationsAreNotRetriedOn500(t *testing.T) {
	var hits atomic.Int32
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	})
	err := c.Rerun(context.Background(), "o/r", 1)
	if err == nil || hits.Load() != 1 {
		t.Fatalf("a POST must be sent once: %v %d", err, hits.Load())
	}
}

func TestOfflineServesStale(t *testing.T) {
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"v"`)
		fmt.Fprint(w, `{"login":"octo"}`)
	})
	ctx := context.Background()
	c.Viewer(ctx)
	c.Base = "http://127.0.0.1:1" // nothing listens here
	var u User
	// the cache key is per URL, so read the same URL through the new base
	c.Base = strings.Replace(c.Base, "127.0.0.1:1", "127.0.0.1:1", 1)
	resp, err := c.Get(ctx, "http://127.0.0.1:1/user", &u)
	if err == nil && resp.Stale {
		t.Fatal("different URL must not be served stale")
	}
	var off *OfflineError
	if !errors.As(err, &off) || !c.Offline() {
		t.Fatalf("want offline error, got %v", err)
	}
}

func TestOfflineFallbackSameURL(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"v"`)
		fmt.Fprint(w, `{"login":"octo"}`)
	}))
	st, _ := store.Open("")
	defer st.Close()
	c := New(&fakeTokens{token: "t"}, st, "")
	c.Base = srv.URL
	c.Viewer(context.Background())
	srv.Close() // GitHub goes away
	var u User
	resp, err := c.Get(context.Background(), "user", &u)
	if err != nil || !resp.Stale || u.Login != "octo" {
		t.Fatalf("stale fallback: %+v %v", resp, err)
	}
}

func TestGraphQLErrors(t *testing.T) {
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"data":null,"errors":[{"type":"NOT_FOUND","message":"Could not resolve to a Repository"}]}`)
	})
	_, err := c.PullDetail(context.Background(), "o/r", 1)
	if err == nil || !strings.Contains(err.Error(), "Could not resolve") {
		t.Fatal(err)
	}
}

func TestOverviewDecoding(t *testing.T) {
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"data":{"viewer":{"login":"octo","name":"Octo","avatarUrl":"https://a/x.png","followers":{"totalCount":3},
		"contributionsCollection":{"totalCommitContributions":10,"totalPullRequestContributions":2,"totalPullRequestReviewContributions":1,"totalIssueContributions":0,
		"contributionCalendar":{"totalContributions":13,"weeks":[{"contributionDays":[{"date":"2026-01-04","contributionCount":5,"contributionLevel":"THIRD_QUARTILE"}]}]}},
		"repositories":{"nodes":[{"nameWithOwner":"octo/a","isPrivate":true,"stargazerCount":4,"forkCount":1,"pushedAt":"2026-12-01T00:00:00Z",
		"primaryLanguage":{"name":"Go","color":"#00ADD8"},"pullRequests":{"totalCount":2},"issues":{"totalCount":1},
		"releases":{"nodes":[{"name":"v1","tagName":"v1","publishedAt":"2026-11-01T00:00:00Z","isPrerelease":false,"isDraft":false}]},
		"defaultBranchRef":{"name":"main","target":{"history":{"nodes":[{"oid":"abc","messageHeadline":"fix","committedDate":"2026-12-01T00:00:00Z","author":{"name":"O","user":{"login":"octo"}},"statusCheckRollup":{"state":"FAILURE"}}]}}}}]}}}}`)
	})
	o, err := c.Overview(context.Background(), 8)
	if err != nil {
		t.Fatal(err)
	}
	if o.Contributions != 13 || len(o.Calendar) != 1 || o.Calendar[0].Level != 3 || o.Repos[0].Commits[0].CI != "FAILURE" || o.Repos[0].Release.Tag != "v1" || !o.Repos[0].Private {
		t.Fatalf("%+v", o)
	}
}

func TestDownloadDoesNotLeakToken(t *testing.T) {
	storage := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Errorf("token sent to storage host")
		}
		fmt.Fprint(w, "log line 1\nlog line 2\n")
	}))
	defer storage.Close()
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		// redirect to a different host, as GitHub does for logs
		http.Redirect(w, r, strings.Replace(storage.URL, "127.0.0.1", "localhost", 1)+"/blob", http.StatusFound)
	})
	var b strings.Builder
	if err := c.Download(context.Background(), JobLogPath("o/r", 7), "", &b, nil); err != nil {
		t.Fatal(err)
	}
	if b.String() != "log line 1\nlog line 2\n" {
		t.Fatal(b.String())
	}
}

func TestSince(t *testing.T) {
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	cases := map[time.Duration]string{30 * time.Second: "now", 5 * time.Minute: "5m", 3 * time.Hour: "3h", 50 * time.Hour: "2d", 30 * 24 * time.Hour: "4w"}
	for d, want := range cases {
		if got := Since(now.Add(-d), now); got != want {
			t.Errorf("%v: %s want %s", d, got, want)
		}
	}
}
