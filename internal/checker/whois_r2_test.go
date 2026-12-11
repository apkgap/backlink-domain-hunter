package checker

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"backlink-domain-hunter/internal/models"
)

func captureWarnLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &buf
}

func TestRDAP404RedirectedToAuthoritativeAvailable(t *testing.T) {
	var registryHits atomic.Int32
	registry := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		registryHits.Add(1)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer registry.Close()
	bootstrap := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, registry.URL+"/domain/example.com", http.StatusFound)
	}))
	defer bootstrap.Close()

	w := NewWhoisChecker(
		WithRDAPEndpoint(bootstrap.URL),
		WithWhoisHTTPClient(bootstrap.Client()),
		WithWhoisLimiter(fastLimiter()),
	)
	res, err := w.CheckDomain(context.Background(), DomainCheck{
		RootDomain: "example.com",
		LinkStatus: models.StatusDeadDomain,
		DNSHasNS:   NSAbsent,
	})
	if err != nil {
		t.Fatalf("CheckDomain: %v", err)
	}
	if res.Availability != models.AvailAvailable {
		t.Fatalf("availability = %q, want AVAILABLE (404 redirected to an authoritative registry)", res.Availability)
	}
	if registryHits.Load() != 1 {
		t.Fatalf("authoritative registry hits = %d, want 1", registryHits.Load())
	}
}

func TestRDAP404FromRdapOrgItselfManualCheck(t *testing.T) {
	buf := captureWarnLog(t)
	rt := roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		return mockResponse(req, http.StatusNotFound), nil
	})
	w := NewWhoisChecker(
		WithWhoisHTTPClient(&http.Client{Transport: rt}),
		WithWhoisLimiter(fastLimiter()),
	)
	res, err := w.CheckDomain(context.Background(), DomainCheck{
		RootDomain: "example.com",
		LinkStatus: models.StatusDeadDomain,
		DNSHasNS:   NSAbsent,
	})
	if err != nil {
		t.Fatalf("CheckDomain: %v", err)
	}
	if res.Availability != models.AvailManualCheck {
		t.Fatalf("availability = %q, want MANUAL_CHECK (404 served by rdap.org itself, not a registry)", res.Availability)
	}
	if !strings.Contains(res.Detail, "rdap.org") {
		t.Fatalf("detail = %q, want it to name the final host rdap.org", res.Detail)
	}
	if !strings.Contains(buf.String(), "rdap.org") {
		t.Fatalf("warn log = %q, want the final host rdap.org logged", buf.String())
	}
}

func TestThWhoisLineAnchoredR2(t *testing.T) {
	cases := []struct {
		name         string
		response     string
		verifiedDead bool
		want         models.DomainAvailability
	}{
		{"banner_midline_not_found_not_available", "% THNIC: the requested domain was not found in our database", true, models.AvailManualCheck},
		{"banner_midline_no_match_not_available", "Error: no match for this query, try again", true, models.AvailManualCheck},
		{"domain_name_space_colon_taken", "Domain Name : example.co.th\nRegistrar: THNIC", false, models.AvailTaken},
		{"tech_contact_space_colon_taken", "Tech Contact : admin@example.co.th", false, models.AvailTaken},
		{"line_start_not_found_available", "NOT FOUND\n", true, models.AvailAvailable},
		{"line_start_no_match_available", `No match for "EXAMPLE.CO.TH".`, true, models.AvailAvailable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fake := startFakeWhois(t, tc.response)
			w := NewWhoisChecker(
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
		})
	}
}
