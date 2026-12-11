package checker

// status_test.go — offline proofs for the HTTP status checker (docs/06 §2.1,
// docs/00 M3 gate). All network I/O goes to httptest servers or injected
// transport/resolver mocks; nothing touches the real internet.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"backlink-domain-hunter/internal/models"
)

// roundTripperFunc adapts a function to http.RoundTripper so tests can inject
// transport-level behavior (DNS errors, timeouts) without real network I/O.
type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// noopSleeper is the injected sleeper used by tests: it records nothing and
// never actually waits, keeping the suite fast and deterministic.
func noopSleeper(ctx context.Context, d time.Duration) error { return ctx.Err() }

// mockResponse builds a minimal response for transport-mock tests.
func mockResponse(req *http.Request, code int) *http.Response {
	return &http.Response{
		StatusCode: code,
		Body:       io.NopCloser(strings.NewReader("")),
		Header:     make(http.Header),
		Request:    req,
	}
}

// dnsNotFoundErr is the DNS failure shape the retry chain must recognize.
func dnsNotFoundErr(name string) error {
	return &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
}

func TestStatusMapping(t *testing.T) {
	cases := []struct {
		code int
		want models.LinkStatus
	}{
		{200, models.StatusActive},
		{204, models.StatusActive},
		{299, models.StatusActive},
		{404, models.StatusBrokenPage},
		{410, models.StatusBrokenPage},
		{403, models.StatusBlockedWAF},
		{429, models.StatusBlockedWAF},
		{503, models.StatusBlockedWAF},
		{500, models.StatusServerErr},
		{502, models.StatusServerErr},
		{504, models.StatusServerErr},
	}
	for _, tc := range cases {
		t.Run(fmt.Sprintf("code_%d", tc.code), func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.code)
			}))
			defer srv.Close()

			got := NewStatusChecker().Check(context.Background(), srv.URL+"/page")
			if got.Status != tc.want {
				t.Fatalf("code %d: status = %q, want %q", tc.code, got.Status, tc.want)
			}
			if got.HTTPCode != tc.code {
				t.Fatalf("code %d: HTTPCode = %d, want %d", tc.code, got.HTTPCode, tc.code)
			}
			// Negative proof (risk #7): WAF codes must never look broken.
			if tc.code == 403 || tc.code == 429 || tc.code == 503 {
				if got.Status == models.StatusBrokenPage {
					t.Fatalf("code %d mapped to BROKEN_404; a WAF is not a dead link", tc.code)
				}
				if got.Status == models.StatusDeadDomain {
					t.Fatalf("code %d mapped to DEAD_DOMAIN", tc.code)
				}
			}
		})
	}
}

func TestHeadFallbackToGet(t *testing.T) {
	for _, headCode := range []int{405, 403, 501} {
		t.Run(fmt.Sprintf("head_%d", headCode), func(t *testing.T) {
			var headCalls, getCalls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodHead {
					headCalls.Add(1)
					w.WriteHeader(headCode)
					return
				}
				getCalls.Add(1)
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte("ok"))
			}))
			defer srv.Close()

			got := NewStatusChecker().Check(context.Background(), srv.URL+"/page")
			if got.Status != models.StatusActive {
				t.Fatalf("HEAD %d -> GET 200: status = %q, want ACTIVE_200", headCode, got.Status)
			}
			if headCalls.Load() != 1 || getCalls.Load() != 1 {
				t.Fatalf("expected exactly 1 HEAD + 1 GET, got HEAD=%d GET=%d", headCalls.Load(), getCalls.Load())
			}
		})
	}
}

func TestHeadFallbackFinalMappingFromGet(t *testing.T) {
	// HEAD 403 -> GET 403 must stay BLOCKED_WAF (final response maps, B12).
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()
	got := NewStatusChecker().Check(context.Background(), srv.URL)
	if got.Status != models.StatusBlockedWAF {
		t.Fatalf("HEAD 403 -> GET 403: status = %q, want BLOCKED_WAF", got.Status)
	}
}

// countingBody tracks how many bytes the checker read and whether it closed
// the body, proving the 32 KB GET-fallback cap.
type countingBody struct {
	io.ReadCloser
	read   atomic.Int64
	closed atomic.Bool
}

func (b *countingBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	b.read.Add(int64(n))
	return n, err
}

func (b *countingBody) Close() error {
	b.closed.Store(true)
	return b.ReadCloser.Close()
}

func TestGetFallbackReadsAtMost32KBThenCloses(t *testing.T) {
	bigBody := strings.Repeat("x", 1<<20) // 1 MB
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, bigBody)
	}))
	defer srv.Close()

	var body *countingBody
	rt := roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		resp, err := http.DefaultTransport.RoundTrip(r)
		if err != nil {
			return nil, err
		}
		if r.Method == http.MethodGet {
			body = &countingBody{ReadCloser: resp.Body}
			resp.Body = body
		}
		return resp, nil
	})
	c := NewStatusChecker(WithStatusHTTPClient(&http.Client{Transport: rt}))
	got := c.Check(context.Background(), srv.URL+"/big")
	if got.Status != models.StatusActive {
		t.Fatalf("status = %q, want ACTIVE_200", got.Status)
	}
	if body == nil {
		t.Fatal("GET fallback never happened")
	}
	if n := body.read.Load(); n > getFallbackBodyLimit {
		t.Fatalf("GET fallback read %d bytes, want <= %d", n, getFallbackBodyLimit)
	}
	if !body.closed.Load() {
		t.Fatal("GET fallback body was not closed")
	}
}

func TestRedirectChainAndCeiling(t *testing.T) {
	// /r/{n} redirects to /r/{n+1} while n < total; /r/{total} returns 200.
	newServer := func(total int) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var n int
			if _, err := fmt.Sscanf(r.URL.Path, "/r/%d", &n); err != nil {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			if n < total {
				http.Redirect(w, r, fmt.Sprintf("/r/%d", n+1), http.StatusFound)
				return
			}
			w.WriteHeader(http.StatusOK)
		}))
	}
	cases := []struct {
		total      int
		wantStatus models.LinkStatus
		wantFinal  string // path suffix
		wantCode   int
	}{
		{3, models.StatusActive, "/r/3", 200},
		{5, models.StatusActive, "/r/5", 200},   // exactly at the ceiling: allowed
		{6, models.StatusRedirect, "/r/5", 302}, // ceiling hit: last 3xx kept
		{10, models.StatusRedirect, "/r/5", 302},
	}
	for _, tc := range cases {
		t.Run(fmt.Sprintf("hops_%d", tc.total), func(t *testing.T) {
			srv := newServer(tc.total)
			defer srv.Close()
			got := NewStatusChecker().Check(context.Background(), srv.URL+"/r/0")
			if got.Status != tc.wantStatus {
				t.Fatalf("total=%d: status = %q, want %q", tc.total, got.Status, tc.wantStatus)
			}
			if got.HTTPCode != tc.wantCode {
				t.Fatalf("total=%d: HTTPCode = %d, want %d", tc.total, got.HTTPCode, tc.wantCode)
			}
			if want := srv.URL + tc.wantFinal; got.FinalURL != want {
				t.Fatalf("total=%d: FinalURL = %q, want %q", tc.total, got.FinalURL, want)
			}
		})
	}
}

func TestNoRedirectFinalURLEqualsTarget(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	target := srv.URL + "/page"
	got := NewStatusChecker().Check(context.Background(), target)
	if got.FinalURL != target {
		t.Fatalf("FinalURL = %q, want %q", got.FinalURL, target)
	}
}

func TestTimeoutRetriesOnceThenTimeout(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		time.Sleep(300 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	c := NewStatusChecker(
		WithStatusHTTPClient(&http.Client{Timeout: 50 * time.Millisecond}),
		WithSleeper(noopSleeper),
	)
	got := c.Check(context.Background(), srv.URL)
	if got.Status != models.StatusTimeout {
		t.Fatalf("status = %q, want TIMEOUT", got.Status)
	}
	if calls.Load() != 2 {
		t.Fatalf("timeout must retry exactly once: got %d attempts, want 2", calls.Load())
	}
}

func TestTimeoutThenSuccess(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			time.Sleep(300 * time.Millisecond)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	c := NewStatusChecker(
		WithStatusHTTPClient(&http.Client{Timeout: 50 * time.Millisecond}),
		WithSleeper(noopSleeper),
	)
	got := c.Check(context.Background(), srv.URL)
	if got.Status != models.StatusActive {
		t.Fatalf("status = %q, want ACTIVE_200 after one timeout retry", got.Status)
	}
}

// recordingSleeper captures the delays the DNS chain waits between rounds.
type recordingSleeper struct {
	mu     sync.Mutex
	delays []time.Duration
}

func (s *recordingSleeper) sleep(ctx context.Context, d time.Duration) error {
	s.mu.Lock()
	s.delays = append(s.delays, d)
	s.mu.Unlock()
	return ctx.Err()
}

func TestDeadDomainRequiresRetryAndNSVerification(t *testing.T) {
	var attempts, rootCalls, canaryCalls atomic.Int32
	sleeper := &recordingSleeper{}
	rt := roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		attempts.Add(1)
		return nil, dnsNotFoundErr(r.URL.Hostname())
	})
	c := NewStatusChecker(
		WithStatusHTTPClient(&http.Client{Transport: rt}),
		WithLookupNS(func(ctx context.Context, domain string) ([]*net.NS, error) {
			switch domain {
			case "example.com":
				rootCalls.Add(1)
				return nil, dnsNotFoundErr(domain) // root confirmed to have no NS
			case "com":
				canaryCalls.Add(1)
				return []*net.NS{{Host: "ns1.com."}}, nil // resolver works: TLD has NS
			default:
				t.Errorf("LookupNS called on unexpected %q", domain)
				return nil, dnsNotFoundErr(domain)
			}
		}),
		WithSleeper(sleeper.sleep),
	)
	got := c.Check(context.Background(), "http://dead.example.com/page")
	if got.Status != models.StatusDeadDomain {
		t.Fatalf("status = %q, want DEAD_DOMAIN", got.Status)
	}
	if !got.DeadVerified || got.DNSHasNS != NSAbsent {
		t.Fatalf("DEAD_DOMAIN without verified evidence: DeadVerified=%v DNSHasNS=%d", got.DeadVerified, got.DNSHasNS)
	}
	if attempts.Load() != 1+DNSRetryRounds {
		t.Fatalf("attempts = %d, want initial + %d retries", attempts.Load(), DNSRetryRounds)
	}
	if rootCalls.Load() != 1 {
		t.Fatalf("root LookupNS calls = %d, want 1", rootCalls.Load())
	}
	if canaryCalls.Load() != 1 {
		t.Fatalf("TLD canary LookupNS calls = %d, want 1", canaryCalls.Load())
	}
	sleeper.mu.Lock()
	defer sleeper.mu.Unlock()
	if len(sleeper.delays) != DNSRetryRounds {
		t.Fatalf("slept %d times, want %d", len(sleeper.delays), DNSRetryRounds)
	}
	for _, d := range sleeper.delays {
		if d != DNSRetryDelay {
			t.Fatalf("DNS retry delay = %v, want %v", d, DNSRetryDelay)
		}
	}
}

func TestDeadDomainNegativeProofs(t *testing.T) {
	cases := []struct {
		name       string
		ns         []*net.NS
		nsErr      error
		wantStatus models.LinkStatus // exact expected status
	}{
		{
			name:       "NS_present_means_not_dead",
			ns:         []*net.NS{{Host: "ns1.example.com."}},
			wantStatus: models.StatusBrokenPage, // host gone, root alive
		},
		{
			name:       "NS_inconclusive_means_not_dead",
			nsErr:      errors.New("dns: SERVFAIL"),
			wantStatus: models.StatusTimeout,
		},
		{
			name:       "NS_empty_slice_means_dead",
			ns:         []*net.NS{},
			wantStatus: models.StatusDeadDomain,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rt := roundTripperFunc(func(r *http.Request) (*http.Response, error) {
				return nil, dnsNotFoundErr(r.URL.Hostname())
			})
			c := NewStatusChecker(
				WithStatusHTTPClient(&http.Client{Transport: rt}),
				WithLookupNS(func(ctx context.Context, domain string) ([]*net.NS, error) {
					if domain == "com" {
						return []*net.NS{{Host: "ns1.com."}}, nil // TLD canary present
					}
					return tc.ns, tc.nsErr
				}),
				WithSleeper(noopSleeper),
			)
			got := c.Check(context.Background(), "http://dead.example.com/page")
			if got.Status != tc.wantStatus {
				t.Fatalf("status = %q, want %q", got.Status, tc.wantStatus)
			}
			if tc.wantStatus != models.StatusDeadDomain && got.DeadVerified {
				t.Fatal("DeadVerified set on a non-DEAD_DOMAIN result")
			}
			if tc.name == "NS_inconclusive_means_not_dead" && got.Status == models.StatusDeadDomain {
				t.Fatal("inconclusive NS lookup produced DEAD_DOMAIN")
			}
		})
	}
}

func TestTransientDNSFailureRecovers(t *testing.T) {
	var attempts atomic.Int32
	rt := roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		if attempts.Add(1) <= 2 {
			return nil, dnsNotFoundErr(r.URL.Hostname())
		}
		return mockResponse(r, http.StatusOK), nil
	})
	c := NewStatusChecker(
		WithStatusHTTPClient(&http.Client{Transport: rt}),
		WithLookupNS(func(ctx context.Context, domain string) ([]*net.NS, error) {
			t.Error("LookupNS must not run when a retry succeeds")
			return nil, nil
		}),
		WithSleeper(noopSleeper),
	)
	got := c.Check(context.Background(), "http://flaky.example.com/page")
	if got.Status != models.StatusActive {
		t.Fatalf("status = %q, want ACTIVE_200 after transient DNS failure", got.Status)
	}
	if attempts.Load() != 3 {
		t.Fatalf("attempts = %d, want 3", attempts.Load())
	}
}

func TestNonNotFoundDNSErrorNeverDead(t *testing.T) {
	rt := roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		return nil, &net.DNSError{Err: "server misbehaving", Name: r.URL.Hostname(), IsNotFound: false}
	})
	c := NewStatusChecker(
		WithStatusHTTPClient(&http.Client{Transport: rt}),
		WithLookupNS(func(ctx context.Context, domain string) ([]*net.NS, error) {
			return nil, errors.New("dns: SERVFAIL")
		}),
		WithSleeper(noopSleeper),
	)
	got := c.Check(context.Background(), "http://servfail.example.com/page")
	if got.Status == models.StatusDeadDomain {
		t.Fatal("SERVFAIL (not a confirmed NXDOMAIN) produced DEAD_DOMAIN")
	}
}

func TestConnectionRefusedIsNotDeadOrBroken(t *testing.T) {
	rt := roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		return nil, &net.OpError{Op: "dial", Err: errors.New("connection refused")}
	})
	c := NewStatusChecker(WithStatusHTTPClient(&http.Client{Transport: rt}), WithSleeper(noopSleeper))
	got := c.Check(context.Background(), "http://refused.example.com/page")
	if got.Status == models.StatusDeadDomain || got.Status == models.StatusBrokenPage {
		t.Fatalf("connection refused mapped to %q; must not imply dead domain or broken page", got.Status)
	}
}

func TestRealisticHeaders(t *testing.T) {
	var gotUA, gotAccept string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUA = r.Header.Get("User-Agent")
		gotAccept = r.Header.Get("Accept")
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	NewStatusChecker().Check(context.Background(), srv.URL)
	if !strings.Contains(gotUA, "Chrome/") || !strings.Contains(gotUA, "Windows NT 10.0") {
		t.Fatalf("User-Agent %q is not a realistic Chrome-on-Windows UA", gotUA)
	}
	if !strings.Contains(gotAccept, "text/html") {
		t.Fatalf("Accept %q missing text/html", gotAccept)
	}
}

func TestInvalidURLs(t *testing.T) {
	c := NewStatusChecker()
	for _, raw := range []string{"ftp://example.com/x", "://bad", "", "not a url"} {
		got := c.Check(context.Background(), raw)
		if got.Status == models.StatusBrokenPage {
			t.Fatalf("invalid URL %q: status = %q, must not be BROKEN_404", raw, got.Status)
		}
		if got.Status != models.StatusBlockedWAF {
			t.Fatalf("invalid URL %q: status = %q, want the safe BLOCKED_WAF state", raw, got.Status)
		}
	}
}

func TestCanceledContextMakesNoRequests(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	got := NewStatusChecker().Check(ctx, srv.URL)
	if calls.Load() != 0 {
		t.Fatalf("canceled ctx still made %d requests", calls.Load())
	}
	if got.Status == models.StatusActive {
		t.Fatal("canceled ctx produced ACTIVE_200")
	}
}
