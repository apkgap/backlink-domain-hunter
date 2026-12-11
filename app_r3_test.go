package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"backlink-domain-hunter/internal/checker"
	"backlink-domain-hunter/internal/models"
)

func TestAppPipelineDelayDefaultsAndExplicit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	cases := []struct {
		name             string
		minMs, maxMs     int
		wantMin, wantMax time.Duration
	}{
		{"defaults", 0, 0, 800 * time.Millisecond, 2500 * time.Millisecond},
		{"explicit", 20, 30, 20 * time.Millisecond, 30 * time.Millisecond},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			app, _, store := newTestApp(t, withFakeBrowser(newFakeBrowser()))
			jobID, err := store.CreateJob(context.Background(), models.ScanConfig{SeedURLs: []string{srv.URL}})
			if err != nil {
				t.Fatal(err)
			}
			cfg := models.ScanConfig{MinDelayMs: tc.minMs, MaxDelayMs: tc.maxMs, CheckHTTPStatus: true}
			var mu sync.Mutex
			var delays []time.Duration
			opts := app.pipelineOptions(&cfg)
			opts = append(opts,
				checker.WithStatusChecker(checker.NewStatusChecker(checker.WithStatusHTTPClient(srv.Client()))),
				checker.WithWhoisChecks(false),
				checker.WithWaybackChecks(false),
				checker.WithFlagChecks(false),
				checker.WithPipelineSleeper(func(ctx context.Context, d time.Duration) error {
					mu.Lock()
					delays = append(delays, d)
					mu.Unlock()
					return ctx.Err()
				}),
			)
			p := checker.NewPipeline(store, jobID, opts...)
			t.Cleanup(p.Close)
			link := models.OutboundLink{
				JobID:            jobID,
				SourceRootDomain: "example.com",
				SourceURL:        srv.URL + "/src",
				TargetURL:        srv.URL + "/out",
				TargetHost:       "127.0.0.1",
				TargetRootDomain: "example.com",
			}
			if err := p.ProcessLinks(context.Background(), []models.OutboundLink{link}); err != nil {
				t.Fatal(err)
			}
			mu.Lock()
			defer mu.Unlock()
			if len(delays) != 1 {
				t.Fatalf("delay count = %d, want 1", len(delays))
			}
			if delays[0] < tc.wantMin || delays[0] > tc.wantMax {
				t.Fatalf("jitter %v outside [%v,%v]", delays[0], tc.wantMin, tc.wantMax)
			}
		})
	}
}
