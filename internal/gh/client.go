// Package gh is Tendril's GitHub REST and GraphQL client. GETs are
// conditional: a stored ETag turns an unchanged response into a 304 that
// costs no rate limit. The client watches the rate limit, waits out a
// secondary limit, retries server errors with backoff and, when the network
// is gone, serves what it last saw, marked stale.
package gh

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/aethctl/tendril/internal/store"
)

// TokenSource hands out the current token.
type TokenSource interface {
	Token(ctx context.Context) (string, error)
	Forget()
}

// Client talks to one GitHub API.
type Client struct {
	Base      string // https://api.github.com
	HTTP      *http.Client
	Tokens    TokenSource
	Cache     *store.Store // optional
	UserAgent string
	// Sleep waits between retries; tests replace it.
	Sleep func(ctx context.Context, d time.Duration) error

	mu      sync.Mutex
	rate    Rate
	offline bool
	account string // cache namespace: responses never cross accounts
}

// Rate is the core rate limit as GitHub last reported it.
type Rate struct {
	Limit     int
	Remaining int
	Reset     time.Time
	Used      int
	Known     bool
}

// ErrUnauthorized means the token was rejected: expired or revoked.
var ErrUnauthorized = errors.New("GitHub rejected the sign-in; it may have expired or been revoked")

// ErrNotFound means the resource does not exist or is not visible.
var ErrNotFound = errors.New("not found on GitHub, or you do not have access")

// RateLimitError means a limit stopped the request.
type RateLimitError struct {
	Reset     time.Time
	Secondary bool
}

func (e *RateLimitError) Error() string {
	if e.Secondary {
		return "GitHub asked Tendril to slow down; it will try again shortly"
	}
	return fmt.Sprintf("GitHub API limit reached; it resets at %s", e.Reset.Local().Format("15:04"))
}

// APIError is any other unsuccessful response.
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("GitHub: %s (%d)", e.Message, e.Status)
	}
	return fmt.Sprintf("GitHub answered %d", e.Status)
}

// OfflineError wraps a network failure.
type OfflineError struct{ Err error }

func (e *OfflineError) Error() string { return "GitHub is unreachable: " + e.Err.Error() }
func (e *OfflineError) Unwrap() error { return e.Err }

// New returns a client for api.github.com.
func New(tokens TokenSource, cache *store.Store, userAgent string) *Client {
	return &Client{
		Base:      "https://api.github.com",
		HTTP:      &http.Client{Timeout: 30 * time.Second},
		Tokens:    tokens,
		Cache:     cache,
		UserAgent: userAgent,
	}
}

// SetAccount namespaces the cache by login, so one account's private data is
// never served to another.
func (c *Client) SetAccount(login string) {
	c.mu.Lock()
	c.account = login
	c.mu.Unlock()
}

// Rate returns the last known core rate limit.
func (c *Client) Rate() Rate {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.rate
}

// Offline reports whether the last request failed to reach GitHub.
func (c *Client) Offline() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.offline
}

// Response is a decoded result with where it came from.
type Response struct {
	Status int
	Header http.Header
	Body   []byte
	Stale  bool // served from cache because GitHub was unreachable
	Cached bool // GitHub said 304 Not Modified
	Next   string
}

func (c *Client) sleep(ctx context.Context, d time.Duration) error {
	if c.Sleep != nil {
		return c.Sleep(ctx, d)
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (c *Client) url(path string) string {
	if strings.HasPrefix(path, "https://") || strings.HasPrefix(path, "http://") {
		return path
	}
	return strings.TrimSuffix(c.Base, "/") + "/" + strings.TrimPrefix(path, "/")
}

// Do sends one request. GET requests are conditional and cached; other
// methods are sent once (with retries only before GitHub has seen them).
func (c *Client) Do(ctx context.Context, method, path string, body any) (*Response, error) {
	var payload []byte
	if body != nil {
		var err error
		if payload, err = json.Marshal(body); err != nil {
			return nil, err
		}
	}
	target := c.url(path)
	c.mu.Lock()
	key := c.account + " " + target
	c.mu.Unlock()
	var cached store.CacheEntry
	var haveCache bool
	if method == http.MethodGet && c.Cache != nil {
		cached, haveCache = c.Cache.CacheGet(ctx, key)
	}

	backoff := 500 * time.Millisecond
	for attempt := 0; ; attempt++ {
		if err := c.waitForRate(ctx); err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(payload))
		if err != nil {
			return nil, err
		}
		token, err := c.Tokens.Token(ctx)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Accept", "application/vnd.github+json")
		req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
		if c.UserAgent != "" {
			req.Header.Set("User-Agent", c.UserAgent)
		}
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if haveCache {
			if cached.ETag != "" {
				req.Header.Set("If-None-Match", cached.ETag)
			} else if cached.Modified != "" {
				req.Header.Set("If-Modified-Since", cached.Modified)
			}
		}
		resp, err := c.HTTP.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if isNetwork(err) {
				c.setOffline(true)
				if haveCache {
					return &Response{Status: http.StatusOK, Body: cached.Body, Stale: true}, nil
				}
				if attempt < 2 && method == http.MethodGet {
					if err := c.sleep(ctx, jitter(backoff)); err != nil {
						return nil, err
					}
					backoff *= 2
					continue
				}
				return nil, &OfflineError{Err: err}
			}
			return nil, err
		}
		c.setOffline(false)
		data, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
		resp.Body.Close()
		if err != nil {
			return nil, err
		}
		c.noteRate(resp.Header)
		out := &Response{Status: resp.StatusCode, Header: resp.Header, Body: data, Next: nextLink(resp.Header.Get("Link"))}

		switch {
		case resp.StatusCode == http.StatusNotModified && haveCache:
			c.Cache.CacheTouch(ctx, key, time.Now())
			out.Status, out.Body, out.Cached = http.StatusOK, cached.Body, true
			return out, nil
		case resp.StatusCode >= 200 && resp.StatusCode < 300:
			if method == http.MethodGet && c.Cache != nil {
				etag, mod := resp.Header.Get("ETag"), resp.Header.Get("Last-Modified")
				if etag != "" || mod != "" {
					_ = c.Cache.CachePut(ctx, key, store.CacheEntry{ETag: etag, Modified: mod, Body: data, Fetched: time.Now()})
				}
			}
			return out, nil
		case resp.StatusCode == http.StatusUnauthorized:
			c.Tokens.Forget()
			return nil, ErrUnauthorized
		case resp.StatusCode == http.StatusNotFound:
			return nil, ErrNotFound
		case resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests:
			if rl := rateLimited(resp); rl != nil {
				if rl.Secondary && attempt < 2 {
					wait := time.Until(rl.Reset)
					if wait > 0 && wait <= 90*time.Second {
						if err := c.sleep(ctx, wait); err != nil {
							return nil, err
						}
						continue
					}
				}
				if haveCache && method == http.MethodGet {
					return &Response{Status: http.StatusOK, Body: cached.Body, Stale: true}, rl
				}
				return nil, rl
			}
			return nil, apiError(resp.StatusCode, data)
		case resp.StatusCode >= 500 && attempt < 3 && (method == http.MethodGet || resp.StatusCode == http.StatusBadGateway):
			if err := c.sleep(ctx, jitter(backoff)); err != nil {
				return nil, err
			}
			backoff *= 2
			continue
		default:
			return nil, apiError(resp.StatusCode, data)
		}
	}
}

// waitForRate refuses early when the core limit is spent, rather than
// sending a request GitHub will reject.
func (c *Client) waitForRate(ctx context.Context) error {
	c.mu.Lock()
	r := c.rate
	c.mu.Unlock()
	if r.Known && r.Remaining == 0 && time.Now().Before(r.Reset) {
		return &RateLimitError{Reset: r.Reset}
	}
	return nil
}

func (c *Client) setOffline(v bool) {
	c.mu.Lock()
	c.offline = v
	c.mu.Unlock()
}

func (c *Client) noteRate(h http.Header) {
	if h.Get("X-RateLimit-Resource") != "" && h.Get("X-RateLimit-Resource") != "core" {
		return // search and GraphQL have their own buckets
	}
	limit, err1 := strconv.Atoi(h.Get("X-RateLimit-Limit"))
	remaining, err2 := strconv.Atoi(h.Get("X-RateLimit-Remaining"))
	reset, err3 := strconv.ParseInt(h.Get("X-RateLimit-Reset"), 10, 64)
	if err1 != nil || err2 != nil || err3 != nil {
		return
	}
	used, _ := strconv.Atoi(h.Get("X-RateLimit-Used"))
	c.mu.Lock()
	c.rate = Rate{Limit: limit, Remaining: remaining, Reset: time.Unix(reset, 0), Used: used, Known: true}
	c.mu.Unlock()
}

func rateLimited(resp *http.Response) *RateLimitError {
	if ra := resp.Header.Get("Retry-After"); ra != "" {
		secs, _ := strconv.Atoi(ra)
		return &RateLimitError{Reset: time.Now().Add(time.Duration(secs) * time.Second), Secondary: true}
	}
	if resp.Header.Get("X-RateLimit-Remaining") == "0" {
		reset, _ := strconv.ParseInt(resp.Header.Get("X-RateLimit-Reset"), 10, 64)
		return &RateLimitError{Reset: time.Unix(reset, 0)}
	}
	return nil
}

func apiError(status int, body []byte) error {
	var msg struct {
		Message string `json:"message"`
		Errors  []struct {
			Message string `json:"message"`
			Code    string `json:"code"`
			Field   string `json:"field"`
		} `json:"errors"`
	}
	_ = json.Unmarshal(body, &msg)
	text := msg.Message
	for _, e := range msg.Errors {
		detail := e.Message
		if detail == "" && e.Code != "" {
			detail = e.Field + " " + e.Code
		}
		if detail != "" {
			text += "; " + detail
		}
	}
	return &APIError{Status: status, Message: text}
}

func isNetwork(err error) bool {
	var netErr net.Error
	var opErr *net.OpError
	var dnsErr *net.DNSError
	var urlErr *url.Error
	return errors.As(err, &opErr) || errors.As(err, &dnsErr) || (errors.As(err, &netErr) && netErr.Timeout()) || (errors.As(err, &urlErr) && strings.Contains(urlErr.Error(), "connection"))
}

func jitter(d time.Duration) time.Duration {
	return d/2 + time.Duration(rand.Int64N(int64(d)))
}

// nextLink reads rel="next" from a Link header.
func nextLink(link string) string {
	for _, part := range strings.Split(link, ",") {
		seg := strings.Split(part, ";")
		if len(seg) < 2 {
			continue
		}
		for _, attr := range seg[1:] {
			if strings.TrimSpace(attr) == `rel="next"` {
				return strings.Trim(strings.TrimSpace(seg[0]), "<>")
			}
		}
	}
	return ""
}

// Get decodes one GET into out.
func (c *Client) Get(ctx context.Context, path string, out any) (*Response, error) {
	resp, err := c.Do(ctx, http.MethodGet, path, nil)
	if resp == nil {
		return nil, err
	}
	if out != nil && len(resp.Body) > 0 {
		if derr := json.Unmarshal(resp.Body, out); derr != nil {
			return resp, fmt.Errorf("GitHub sent an unexpected answer: %w", derr)
		}
	}
	return resp, err
}

// Send performs a mutation and decodes the answer into out (which may be nil).
func (c *Client) Send(ctx context.Context, method, path string, body, out any) error {
	resp, err := c.Do(ctx, method, path, body)
	if err != nil {
		return err
	}
	if out != nil && len(resp.Body) > 0 {
		return json.Unmarshal(resp.Body, out)
	}
	return nil
}

// Pages follows Link headers, decoding each page of a JSON array into a new
// slice and appending it, up to maxPages pages (0: no cap).
func Pages[T any](ctx context.Context, c *Client, path string, maxPages int) ([]T, bool, error) {
	var all []T
	stale := false
	next := path
	for page := 0; next != "" && (maxPages == 0 || page < maxPages); page++ {
		var items []T
		resp, err := c.Get(ctx, next, &items)
		if err != nil && resp == nil {
			return all, stale, err
		}
		stale = stale || resp.Stale
		all = append(all, items...)
		if err != nil {
			return all, stale, err
		}
		next = resp.Next
	}
	return all, stale, nil
}

// GraphQL runs a query and decodes data into out.
func (c *Client) GraphQL(ctx context.Context, query string, vars map[string]any, out any) error {
	body := map[string]any{"query": query, "variables": vars}
	resp, err := c.Do(ctx, http.MethodPost, "graphql", body)
	if err != nil {
		return err
	}
	var envelope struct {
		Data   json.RawMessage `json:"data"`
		Errors []struct {
			Message string `json:"message"`
			Type    string `json:"type"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(resp.Body, &envelope); err != nil {
		return err
	}
	if len(envelope.Errors) > 0 && len(envelope.Data) <= 4 {
		if envelope.Errors[0].Type == "RATE_LIMITED" {
			return &RateLimitError{Reset: time.Now().Add(time.Minute), Secondary: true}
		}
		return &APIError{Status: 200, Message: envelope.Errors[0].Message}
	}
	return json.Unmarshal(envelope.Data, out)
}
