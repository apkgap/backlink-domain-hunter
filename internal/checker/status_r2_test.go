package checker

import (
	"context"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"

	"backlink-domain-hunter/internal/models"
)

func TestDNSCanaryBrokenResolverNoMassDeadDomain(t *testing.T) {
	var calls sync.Map
	lookup := func(ctx context.Context, domain string) ([]*net.NS, error) {
		v, _ := calls.LoadOrStore(domain, &atomic.Int32{})
		v.(*atomic.Int32).Add(1)
		return nil, dnsNotFoundErr(domain) // NXDOMAIN everywhere: broken resolver
	}
	rt := roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		return nil, dnsNotFoundErr(r.URL.Hostname())
	})
	c := NewStatusChecker(
		WithStatusHTTPClient(&http.Client{Transport: rt}),
		WithLookupNS(lookup),
		WithSleeper(noopSleeper),
	)
	urls := []string{
		"http://dead1.example.com/page",
		"http://dead2.example.com/page",
		"http://dead.example.net/page",
		"http://gone.example.org/page",
	}
	for _, u := range urls {
		got := c.Check(context.Background(), u)
		if got.Status == models.StatusDeadDomain {
			t.Fatalf("%s: broken resolver mass-produced DEAD_DOMAIN", u)
		}
		if got.Status != models.StatusTimeout {
			t.Fatalf("%s: status = %q, want TIMEOUT (canary downgrade)", u, got.Status)
		}
		if got.DeadVerified {
			t.Fatalf("%s: DeadVerified set despite a broken resolver", u)
		}
	}
	for _, tld := range []string{"com", "net", "org"} {
		v, ok := calls.Load(tld)
		if !ok {
			t.Fatalf("canary never queried TLD %q", tld)
		}
		if n := v.(*atomic.Int32).Load(); n != 1 {
			t.Fatalf("canary for %q queried %d times, want 1 (cached per run)", tld, n)
		}
	}
}

func TestDNSCanaryPresentAllowsDeadDomain(t *testing.T) {
	rt := roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		return nil, dnsNotFoundErr(r.URL.Hostname())
	})
	c := NewStatusChecker(
		WithStatusHTTPClient(&http.Client{Transport: rt}),
		WithLookupNS(func(ctx context.Context, domain string) ([]*net.NS, error) {
			if domain == "com" {
				return []*net.NS{{Host: "ns1.com."}}, nil
			}
			return nil, dnsNotFoundErr(domain)
		}),
		WithSleeper(noopSleeper),
	)
	got := c.Check(context.Background(), "http://dead.example.com/page")
	if got.Status != models.StatusDeadDomain {
		t.Fatalf("status = %q, want DEAD_DOMAIN when the TLD canary is present", got.Status)
	}
	if !got.DeadVerified || got.DNSHasNS != NSAbsent {
		t.Fatalf("evidence = DeadVerified:%v DNSHasNS:%d, want true/NSAbsent", got.DeadVerified, got.DNSHasNS)
	}
}
