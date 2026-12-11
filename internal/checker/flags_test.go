package checker

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"backlink-domain-hunter/internal/models"
)

func TestDetectFlags(t *testing.T) {
	cases := []struct {
		name      string
		code      int
		body      string
		finalURL  string
		targetURL string
		want      string
	}{
		{"clean_200", 200, "<html><head><title>Healthy Page</title></head><body>A normal article about hosting.</body></html>", "", "https://a.com/x", ""},
		{"non_200_ignored", 404, "This domain is for sale", "", "https://a.com/x", ""},
		{"parked_for_sale", 200, "<html><body>This domain is for sale.</body></html>", "", "https://a.com/x", "parked"},
		{"parked_sedo", 200, "<html><body>Buy this domain at Sedo.</body></html>", "", "https://a.com/x", "parked"},
		{"parked_parkingcrew", 200, "<html><body>parkingcrew.net parked free</body></html>", "", "https://a.com/x", "parked"},
		{"soft404_title", 200, "<html><head><title>404 Not Found</title></head><body>Sorry.</body></html>", "", "https://a.com/x", "soft404"},
		{"soft404_small_body", 200, "page not found", "", "https://a.com/x", "soft404"},
		{"large_body_error_word_not_soft404", 200, "<html><head><title>Error Handling in Go</title></head><body>" + strings.Repeat("real content ", 200) + "error</body></html>", "", "https://a.com/x", ""},
		{"hijack_other_root_home", 200, "<html><body>ok</body></html>", "https://other.com/", "https://a.com/deep/page", "hijack"},
		{"hijack_other_root_parked", 200, "<html><body>This domain is for sale.</body></html>", "https://other.com/landing", "https://a.com/deep/page", "parked,hijack"},
		{"same_root_redirect_not_hijack", 200, "<html><body>ok</body></html>", "https://a.com/", "https://a.com/deep/page", ""},
		{"no_redirect_not_hijack", 200, "<html><body>ok</body></html>", "", "https://a.com/x", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := DetectFlags(tc.code, tc.body, tc.finalURL, tc.targetURL)
			if got != tc.want {
				t.Fatalf("DetectFlags = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestPipelinePersistsParkedFlagWithoutChangingStatus(t *testing.T) {
	body := "<html><head><title>Domain parked</title></head><body>This domain is for sale. Buy this domain at sedo.</body></html>"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	s := newTestStore(t)
	jobID := newTestJob(t, s)
	p := NewPipeline(s, jobID,
		WithStatusChecker(NewStatusChecker(WithStatusHTTPClient(srv.Client()))),
		WithWhoisChecks(false),
		WithWaybackChecks(false),
		WithPipelineSleeper(noopSleeper),
	)
	t.Cleanup(p.Close)

	link := testLink(jobID, "https://seed.example.com/p1", srv.URL+"/page", "127.0.0.1", "example.com")
	if err := p.ProcessLinks(context.Background(), []models.OutboundLink{link}); err != nil {
		t.Fatalf("ProcessLinks: %v", err)
	}
	rows := queryAll(t, s, jobID)
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want 1", len(rows))
	}
	if rows[0].Status != models.StatusActive {
		t.Fatalf("status = %q, want ACTIVE_200 (flags must not change status)", rows[0].Status)
	}
	if !strings.Contains(rows[0].Flags, "parked") {
		t.Fatalf("flags = %q, want parked persisted", rows[0].Flags)
	}
}

func TestPipelineCleanPageHasNoFlags(t *testing.T) {
	body := "<html><head><title>Healthy</title></head><body>A normal article.</body></html>"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	s := newTestStore(t)
	jobID := newTestJob(t, s)
	p := NewPipeline(s, jobID,
		WithStatusChecker(NewStatusChecker(WithStatusHTTPClient(srv.Client()))),
		WithWhoisChecks(false),
		WithWaybackChecks(false),
		WithPipelineSleeper(noopSleeper),
	)
	t.Cleanup(p.Close)

	link := testLink(jobID, "https://seed.example.com/p1", srv.URL+"/page", "127.0.0.1", "example.com")
	if err := p.ProcessLinks(context.Background(), []models.OutboundLink{link}); err != nil {
		t.Fatalf("ProcessLinks: %v", err)
	}
	rows := queryAll(t, s, jobID)
	if rows[0].Flags != "" {
		t.Fatalf("flags = %q, want empty for a clean page", rows[0].Flags)
	}
}
