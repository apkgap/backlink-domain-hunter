package checker

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"backlink-domain-hunter/internal/models"
)

func TestRedirectedFlagForChainBackToTarget(t *testing.T) {
	var aHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/a":
			if aHits.Add(1) == 1 {
				http.Redirect(w, r, "/b", http.StatusFound)
				return
			}
			w.WriteHeader(http.StatusOK)
		case "/b":
			http.Redirect(w, r, "/a", http.StatusFound)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	target := srv.URL + "/a"
	got := NewStatusChecker().Check(context.Background(), target)
	if got.Status != models.StatusActive {
		t.Fatalf("status = %q, want ACTIVE_200", got.Status)
	}
	if got.FinalURL != target {
		t.Fatalf("FinalURL = %q, want the chain to end back at %q", got.FinalURL, target)
	}
	if !got.Redirected {
		t.Fatal("Redirected must be true for an A→B→A chain even though FinalURL equals the target")
	}
}

func TestNoRedirectNotFlagged(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	got := NewStatusChecker().Check(context.Background(), srv.URL+"/page")
	if got.Redirected {
		t.Fatal("Redirected must be false when no redirect occurred")
	}
}

func TestTCPWhoisHonorsContext(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	w := NewWhoisChecker(
		WithTCPQuery(func(domain, server string) (string, error) {
			<-release
			return "Domain Name: example.th\n", nil
		}),
		WithWhoisLimiter(fastLimiter()),
	)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(30 * time.Millisecond)
		cancel()
	}()
	start := time.Now()
	res, err := w.CheckDomain(ctx, DomainCheck{RootDomain: "example.th", LinkStatus: models.StatusDeadDomain, DNSHasNS: NSAbsent})
	if err != nil {
		t.Fatalf("CheckDomain: %v", err)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatal("TCP WHOIS query did not abort on ctx cancellation")
	}
	if res.Availability != models.AvailManualCheck {
		t.Fatalf("canceled TCP WHOIS availability = %q, want MANUAL_CHECK", res.Availability)
	}
}
