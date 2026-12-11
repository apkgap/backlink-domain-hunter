package checker

// whois_test.go — offline proofs for the availability safety chain
// (docs/00 B7/B15/B26, docs/02 risk #6, docs/06 §2.1). RDAP runs against
// httptest; TCP WHOIS runs against a fake local listener through the real
// github.com/likexian/whois client. Nothing touches the real internet.

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/time/rate"

	"backlink-domain-hunter/internal/models"
)

// fakeWhois is a local TCP WHOIS listener standing in for whois.thnic.co.th.
type fakeWhois struct {
	addr    string
	count   atomic.Int32
	mu      sync.Mutex
	queries []string
}

func (f *fakeWhois) Queries() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.queries...)
}

// startFakeWhois listens on 127.0.0.1 and answers every query with response,
// then half-closes so the client's ReadAll sees EOF.
func startFakeWhois(t *testing.T, response string) *fakeWhois {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { ln.Close() })
	f := &fakeWhois{addr: ln.Addr().String()}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
				buf := make([]byte, 512)
				n, _ := c.Read(buf)
				f.mu.Lock()
				f.queries = append(f.queries, strings.TrimSpace(string(buf[:n])))
				f.mu.Unlock()
				f.count.Add(1)
				_ = c.SetWriteDeadline(time.Now().Add(2 * time.Second))
				_, _ = c.Write([]byte(response))
				if tc, ok := c.(*net.TCPConn); ok {
					_ = tc.CloseWrite()
				}
			}(conn)
		}
	}()
	return f
}

// fastLimiter removes rate-limit waits from tests.
func fastLimiter() *rate.Limiter { return rate.NewLimiter(rate.Inf, 1) }

func TestRDAP404OnNonAllowlistedTLDNeverAvailable(t *testing.T) {
	var rdapHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rdapHits.Add(1)
		w.WriteHeader(http.StatusNotFound) // would mean AVAILABLE if misrouted
	}))
	defer srv.Close()

	w := NewWhoisChecker(WithRDAPEndpoint(srv.URL), WithWhoisLimiter(fastLimiter()))
	// Even with full verified-dead evidence, a non-allowlisted TLD must not
	// reach RDAP and must not become AVAILABLE (risk #6, B15). io/co/me are
	// real hunting TLDs absent from the current IANA snapshot; the garbage
	// TLD covers unknown zones.
	for _, root := range []string{"example.m3notarealtld", "example.io", "example.co", "example.me"} {
		res, err := w.CheckDomain(context.Background(), DomainCheck{
			RootDomain: root,
			LinkStatus: models.StatusDeadDomain,
			DNSHasNS:   NSAbsent,
		})
		if err != nil {
			t.Fatalf("CheckDomain(%s): %v", root, err)
		}
		if res.Availability == models.AvailAvailable {
			t.Fatalf("RDAP 404 on non-allowlisted %s produced AVAILABLE (false positive!)", root)
		}
		if res.Availability != models.AvailManualCheck {
			t.Fatalf("%s: availability = %q, want MANUAL_CHECK", root, res.Availability)
		}
	}
	if rdapHits.Load() != 0 {
		t.Fatalf("non-allowlisted TLD hit RDAP %d times, want 0", rdapHits.Load())
	}
}

func TestRDAP404AllowlistedRequiresVerifiedDeadEvidence(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	w := NewWhoisChecker(WithRDAPEndpoint(srv.URL), WithWhoisLimiter(fastLimiter()))

	cases := []struct {
		name   string
		status models.LinkStatus
		ns     int
		want   models.DomainAvailability
	}{
		{"verified_dead", models.StatusDeadDomain, NSAbsent, models.AvailAvailable},
		{"dead_unknown_ns", models.StatusDeadDomain, NSUnknown, models.AvailManualCheck},
		{"dead_ns_present", models.StatusDeadDomain, NSPresent, models.AvailManualCheck},
		{"active_row", models.StatusActive, NSUnknown, models.AvailManualCheck},
		{"blocked_row", models.StatusBlockedWAF, NSAbsent, models.AvailManualCheck},
		{"timeout_row", models.StatusTimeout, NSAbsent, models.AvailManualCheck},
		{"broken_row", models.StatusBrokenPage, NSAbsent, models.AvailManualCheck},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := w.CheckDomain(context.Background(), DomainCheck{
				RootDomain: "example.com",
				LinkStatus: tc.status,
				DNSHasNS:   tc.ns,
			})
			if err != nil {
				t.Fatalf("CheckDomain: %v", err)
			}
			if res.Availability != tc.want {
				t.Fatalf("availability = %q, want %q", res.Availability, tc.want)
			}
			if tc.want != models.AvailAvailable && res.Availability == models.AvailAvailable {
				t.Fatal("AVAILABLE without verified-dead evidence (B15 violation)")
			}
			if res.Source != WhoisSourceRDAP {
				t.Fatalf("source = %q, want RDAP", res.Source)
			}
		})
	}
}

func TestRDAPResponseMapping(t *testing.T) {
	cases := []struct {
		code int
		want models.DomainAvailability
	}{
		{200, models.AvailTaken},
		{429, models.AvailManualCheck},
		{500, models.AvailManualCheck},
		{502, models.AvailManualCheck},
		{503, models.AvailManualCheck},
		{403, models.AvailManualCheck},
		{400, models.AvailManualCheck},
	}
	for _, tc := range cases {
		t.Run(fmt.Sprintf("code_%d", tc.code), func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.code)
			}))
			defer srv.Close()
			w := NewWhoisChecker(WithRDAPEndpoint(srv.URL), WithWhoisLimiter(fastLimiter()))
			res, err := w.CheckDomain(context.Background(), DomainCheck{
				RootDomain: "example.com",
				LinkStatus: models.StatusDeadDomain,
				DNSHasNS:   NSAbsent,
			})
			if err != nil {
				t.Fatalf("CheckDomain: %v", err)
			}
			if res.Availability != tc.want {
				t.Fatalf("RDAP %d: availability = %q, want %q", tc.code, res.Availability, tc.want)
			}
		})
	}
}

func TestRDAPRequestPath(t *testing.T) {
	var path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	w := NewWhoisChecker(WithRDAPEndpoint(srv.URL), WithWhoisLimiter(fastLimiter()))
	if _, err := w.CheckDomain(context.Background(), DomainCheck{RootDomain: "example.com"}); err != nil {
		t.Fatal(err)
	}
	if path != "/domain/example.com" {
		t.Fatalf("RDAP path = %q, want /domain/example.com", path)
	}
}

func TestRDAPTransportFailureIsManualCheck(t *testing.T) {
	rt := roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		return nil, context.DeadlineExceeded
	})
	w := NewWhoisChecker(
		WithRDAPEndpoint("http://rdap.invalid"),
		WithWhoisHTTPClient(&http.Client{Transport: rt}),
		WithWhoisLimiter(fastLimiter()),
	)
	res, err := w.CheckDomain(context.Background(), DomainCheck{
		RootDomain: "example.com",
		LinkStatus: models.StatusDeadDomain,
		DNSHasNS:   NSAbsent,
	})
	if err != nil {
		t.Fatalf("transport failure must degrade, not error: %v", err)
	}
	if res.Availability != models.AvailManualCheck {
		t.Fatalf("availability = %q, want MANUAL_CHECK on timeout", res.Availability)
	}
}

func TestThFamilyNeverUsesRDAP(t *testing.T) {
	roots := []string{"example.th", "example.co.th", "example.in.th", "example.or.th", "example.ac.th"}
	for _, root := range roots {
		t.Run(root, func(t *testing.T) {
			var rdapHits atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				rdapHits.Add(1)
				w.WriteHeader(http.StatusNotFound) // the false-AVAILABLE trap
			}))
			defer srv.Close()
			fake := startFakeWhois(t, "Domain Name: "+root+"\nRegistrar: THNIC\nTech Contact: admin\n")

			w := NewWhoisChecker(
				WithRDAPEndpoint(srv.URL),
				WithTHWhoisServer(fake.addr),
				WithWhoisLimiter(fastLimiter()),
			)
			res, err := w.CheckDomain(context.Background(), DomainCheck{
				RootDomain: root,
				LinkStatus: models.StatusDeadDomain,
				DNSHasNS:   NSAbsent,
			})
			if err != nil {
				t.Fatalf("CheckDomain: %v", err)
			}
			if rdapHits.Load() != 0 {
				t.Fatalf("%s reached RDAP %d times; the .th family must NEVER use RDAP (B15)", root, rdapHits.Load())
			}
			if fake.count.Load() != 1 {
				t.Fatalf("%s did not reach TCP WHOIS (hits=%d)", root, fake.count.Load())
			}
			if q := fake.Queries(); len(q) != 1 || q[0] != root {
				t.Fatalf("TCP WHOIS queries = %v, want [%s]", q, root)
			}
			if res.Availability != models.AvailTaken {
				t.Fatalf("availability = %q, want TAKEN from registered markers", res.Availability)
			}
			if res.Source != WhoisSourceWHOISTCP {
				t.Fatalf("source = %q, want WHOIS_TCP", res.Source)
			}
		})
	}
}

func TestThWhoisKeywords(t *testing.T) {
	cases := []struct {
		name         string
		response     string
		verifiedDead bool
		want         models.DomainAvailability
	}{
		{"no_match_verified", `No match for "EXAMPLE.CO.TH".`, true, models.AvailAvailable},
		{"not_found_verified", "NOT FOUND", true, models.AvailAvailable},
		{"no_entries_verified", "No entries found", true, models.AvailAvailable},
		{"no_match_unverified", `No match for "EXAMPLE.CO.TH".`, false, models.AvailManualCheck},
		{"not_found_unverified", "NOT FOUND", false, models.AvailManualCheck},
		{"domain_name_marker", "Domain Name: example.co.th\nStatus: Active", false, models.AvailTaken},
		{"registrar_marker", "Registrar: THNIC Co., Ltd.", false, models.AvailTaken},
		{"tech_contact_marker", "Tech Contact: admin@example.co.th", false, models.AvailTaken},
		{"mixed_markers_ambiguous", "Domain Name: example.co.th\nNOT FOUND", true, models.AvailManualCheck},
		{"garbage_ambiguous", "%%% server busy, try later %%%", true, models.AvailManualCheck},
		{"empty_ambiguous", "", true, models.AvailManualCheck},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fake := startFakeWhois(t, tc.response)
			var rdapHits atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				rdapHits.Add(1)
				w.WriteHeader(http.StatusNotFound)
			}))
			defer srv.Close()
			w := NewWhoisChecker(
				WithRDAPEndpoint(srv.URL),
				WithTHWhoisServer(fake.addr),
				WithWhoisLimiter(fastLimiter()),
			)
			in := DomainCheck{RootDomain: "example.co.th", LinkStatus: models.StatusActive, DNSHasNS: NSUnknown}
			if tc.verifiedDead {
				in.LinkStatus = models.StatusDeadDomain
				in.DNSHasNS = NSAbsent
			}
			res, err := w.CheckDomain(context.Background(), in)
			if err != nil {
				t.Fatalf("CheckDomain: %v", err)
			}
			if res.Availability != tc.want {
				t.Fatalf("response %q: availability = %q, want %q", tc.response, res.Availability, tc.want)
			}
			if rdapHits.Load() != 0 {
				t.Fatal(".co.th reached RDAP")
			}
		})
	}
}

func TestThWhoisTimeoutIsManualCheck(t *testing.T) {
	// Listener accepts but never answers: the client read deadline fires.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				buf := make([]byte, 512)
				_, _ = c.Read(buf)
				time.Sleep(500 * time.Millisecond) // hold the connection open
			}(conn)
		}
	}()

	w := NewWhoisChecker(
		WithTHWhoisServer(ln.Addr().String()),
		WithWhoisTimeout(50*time.Millisecond),
		WithWhoisLimiter(fastLimiter()),
	)
	res, err := w.CheckDomain(context.Background(), DomainCheck{
		RootDomain: "example.co.th",
		LinkStatus: models.StatusDeadDomain,
		DNSHasNS:   NSAbsent,
	})
	if err != nil {
		t.Fatalf("TCP timeout must degrade, not error: %v", err)
	}
	if res.Availability != models.AvailManualCheck {
		t.Fatalf("availability = %q, want MANUAL_CHECK on TCP timeout", res.Availability)
	}
}

func TestThWhoisConnectionFailureIsManualCheck(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close() // nothing listens anymore: connection refused

	w := NewWhoisChecker(WithTHWhoisServer(addr), WithWhoisLimiter(fastLimiter()))
	res, err := w.CheckDomain(context.Background(), DomainCheck{
		RootDomain: "example.co.th",
		LinkStatus: models.StatusDeadDomain,
		DNSHasNS:   NSAbsent,
	})
	if err != nil {
		t.Fatalf("connection failure must degrade, not error: %v", err)
	}
	if res.Availability == models.AvailAvailable {
		t.Fatal("connection failure produced AVAILABLE")
	}
	if res.Availability != models.AvailManualCheck {
		t.Fatalf("availability = %q, want MANUAL_CHECK", res.Availability)
	}
}

func TestWhoisRateLimiterDefaults(t *testing.T) {
	w := NewWhoisChecker()
	if w.limiter.Limit() != rate.Every(WhoisRateInterval) {
		t.Fatalf("limiter rate = %v, want 1 req / %v", w.limiter.Limit(), WhoisRateInterval)
	}
	if w.limiter.Burst() != 1 {
		t.Fatalf("limiter burst = %d, want 1", w.limiter.Burst())
	}

	// Behavioral proof: the second query waits ~1.2 s behind the first.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	wd := NewWhoisChecker(WithRDAPEndpoint(srv.URL)) // default limiter
	start := time.Now()
	for i := 0; i < 2; i++ {
		if _, err := wd.CheckDomain(context.Background(), DomainCheck{RootDomain: "example.com"}); err != nil {
			t.Fatal(err)
		}
	}
	if elapsed := time.Since(start); elapsed < 1100*time.Millisecond {
		t.Fatalf("two queries took %v; rate limiter did not enforce the 1.2 s gap", elapsed)
	}
}

func TestCheckDomainCallableOnAnyRow(t *testing.T) {
	// B26: no internal DEAD_DOMAIN gate — an ACTIVE_200 row can be checked.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	w := NewWhoisChecker(WithRDAPEndpoint(srv.URL), WithWhoisLimiter(fastLimiter()))
	res, err := w.CheckDomain(context.Background(), DomainCheck{
		RootDomain: "example.com",
		LinkStatus: models.StatusActive,
		DNSHasNS:   NSUnknown,
	})
	if err != nil {
		t.Fatalf("CheckDomain on a non-DEAD_DOMAIN row: %v", err)
	}
	if res.Availability != models.AvailTaken {
		t.Fatalf("availability = %q, want TAKEN", res.Availability)
	}
}

func TestIsThFamily(t *testing.T) {
	for _, root := range []string{"example.th", "example.co.th", "example.in.th", "example.or.th", "example.ac.th", "EXAMPLE.CO.TH", "th"} {
		if !IsThFamily(root) {
			t.Errorf("IsThFamily(%q) = false, want true", root)
		}
	}
	for _, root := range []string{"example.com", "example.thnic.com", "example.com.au", "th.example.com"} {
		if IsThFamily(root) {
			t.Errorf("IsThFamily(%q) = true, want false", root)
		}
	}
}
