package checker

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"backlink-domain-hunter/internal/models"
)

var scoreTestNow = time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)

func TestScoreDomainTable(t *testing.T) {
	cases := []struct {
		name        string
		sig         ScoreSignals
		wantScore   int
		wantReasons string
	}{
		{
			name: "perfect_domain_clamps_to_100",
			sig: ScoreSignals{
				WaybackFirstSeen: "2010-06-15",
				WaybackMonths:    80,
				InJobInbound:     25,
				AnchorText:       "original research",
				Availability:     models.AvailAvailable,
			},
			wantScore:   100,
			wantReasons: "age=16y;months=80;injob=25;anchor=clean;flags=none;avail=AVAILABLE",
		},
		{
			name:        "empty_data_stays_mid",
			sig:         ScoreSignals{},
			wantScore:   50,
			wantReasons: "age=none;months=0;injob=0;anchor=clean;flags=none;avail=UNCHECKED",
		},
		{
			name: "spam_anchor_penalty",
			sig: ScoreSignals{
				AnchorText:   "Best Casino Online",
				InJobInbound: 1,
			},
			wantScore:   30,
			wantReasons: "age=none;months=0;injob=1;anchor=spam:casino;flags=none;avail=UNCHECKED",
		},
		{
			name: "thai_spam_in_context",
			sig: ScoreSignals{
				ContextText: "รวมเว็บพนันที่ดีที่สุด",
			},
			wantScore:   30,
			wantReasons: "age=none;months=0;injob=0;anchor=spam:พนัน;flags=none;avail=UNCHECKED",
		},
		{
			name: "spam_case_insensitive",
			sig: ScoreSignals{
				AnchorText: "VIAGRA pills",
			},
			wantScore:   30,
			wantReasons: "age=none;months=0;injob=0;anchor=spam:viagra;flags=none;avail=UNCHECKED",
		},
		{
			name: "parked_penalty",
			sig: ScoreSignals{
				Flags: "parked",
			},
			wantScore:   25,
			wantReasons: "age=none;months=0;injob=0;anchor=clean;flags=parked;avail=UNCHECKED",
		},
		{
			name: "two_flags_penalty",
			sig: ScoreSignals{
				Flags: "parked,soft404",
			},
			wantScore:   0,
			wantReasons: "age=none;months=0;injob=0;anchor=clean;flags=parked,soft404;avail=UNCHECKED",
		},
		{
			name: "flag_penalty_capped_at_50",
			sig: ScoreSignals{
				Flags: "parked,soft404,hijack",
			},
			wantScore:   0,
			wantReasons: "age=none;months=0;injob=0;anchor=clean;flags=parked,soft404,hijack;avail=UNCHECKED",
		},
		{
			name: "clamp_floor_zero",
			sig: ScoreSignals{
				AnchorText:   "casino slot",
				Flags:        "parked,soft404,hijack",
				Availability: models.AvailManualCheck,
			},
			wantScore:   0,
			wantReasons: "age=none;months=0;injob=0;anchor=spam:casino;flags=parked,soft404,hijack;avail=MANUAL_CHECK",
		},
		{
			name: "age_exactly_5_years",
			sig: ScoreSignals{
				WaybackFirstSeen: "2021-12-12",
			},
			wantScore:   65,
			wantReasons: "age=5y;months=0;injob=0;anchor=clean;flags=none;avail=UNCHECKED",
		},
		{
			name: "age_one_day_short_of_5_years",
			sig: ScoreSignals{
				WaybackFirstSeen: "2021-12-13",
			},
			wantScore:   50,
			wantReasons: "age=4y;months=0;injob=0;anchor=clean;flags=none;avail=UNCHECKED",
		},
		{
			name: "age_exactly_10_years",
			sig: ScoreSignals{
				WaybackFirstSeen: "2016-12-12",
			},
			wantScore:   70,
			wantReasons: "age=10y;months=0;injob=0;anchor=clean;flags=none;avail=UNCHECKED",
		},
		{
			name: "months_24_tier",
			sig: ScoreSignals{
				WaybackMonths: 24,
			},
			wantScore:   60,
			wantReasons: "age=none;months=24;injob=0;anchor=clean;flags=none;avail=UNCHECKED",
		},
		{
			name: "months_60_tier",
			sig: ScoreSignals{
				WaybackMonths: 60,
			},
			wantScore:   65,
			wantReasons: "age=none;months=60;injob=0;anchor=clean;flags=none;avail=UNCHECKED",
		},
		{
			name: "months_23_below_tier",
			sig: ScoreSignals{
				WaybackMonths: 23,
			},
			wantScore:   50,
			wantReasons: "age=none;months=23;injob=0;anchor=clean;flags=none;avail=UNCHECKED",
		},
		{
			name: "injob_5_tier",
			sig: ScoreSignals{
				InJobInbound: 5,
			},
			wantScore:   60,
			wantReasons: "age=none;months=0;injob=5;anchor=clean;flags=none;avail=UNCHECKED",
		},
		{
			name: "injob_20_tier",
			sig: ScoreSignals{
				InJobInbound: 20,
			},
			wantScore:   65,
			wantReasons: "age=none;months=0;injob=20;anchor=clean;flags=none;avail=UNCHECKED",
		},
		{
			name: "injob_4_below_tier",
			sig: ScoreSignals{
				InJobInbound: 4,
			},
			wantScore:   50,
			wantReasons: "age=none;months=0;injob=4;anchor=clean;flags=none;avail=UNCHECKED",
		},
		{
			name: "available_bonus",
			sig: ScoreSignals{
				Availability: models.AvailAvailable,
			},
			wantScore:   60,
			wantReasons: "age=none;months=0;injob=0;anchor=clean;flags=none;avail=AVAILABLE",
		},
		{
			name: "manual_check_penalty",
			sig: ScoreSignals{
				Availability: models.AvailManualCheck,
			},
			wantScore:   45,
			wantReasons: "age=none;months=0;injob=0;anchor=clean;flags=none;avail=MANUAL_CHECK",
		},
		{
			name: "taken_neutral",
			sig: ScoreSignals{
				Availability: models.AvailTaken,
			},
			wantScore:   50,
			wantReasons: "age=none;months=0;injob=0;anchor=clean;flags=none;avail=TAKEN",
		},
		{
			name: "unparseable_first_seen_no_panic",
			sig: ScoreSignals{
				WaybackFirstSeen: "not-a-date",
			},
			wantScore:   50,
			wantReasons: "age=none;months=0;injob=0;anchor=clean;flags=none;avail=UNCHECKED",
		},
		{
			name: "future_first_seen_no_credit",
			sig: ScoreSignals{
				WaybackFirstSeen: "2030-01-01",
			},
			wantScore:   50,
			wantReasons: "age=none;months=0;injob=0;anchor=clean;flags=none;avail=UNCHECKED",
		},
		{
			name: "unknown_flag_ignored",
			sig: ScoreSignals{
				Flags: "weird",
			},
			wantScore:   50,
			wantReasons: "age=none;months=0;injob=0;anchor=clean;flags=none;avail=UNCHECKED",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			score, reasons := ScoreDomain(c.sig, scoreTestNow)
			if score != c.wantScore {
				t.Errorf("score = %d, want %d", score, c.wantScore)
			}
			if reasons != c.wantReasons {
				t.Errorf("reasons = %q, want %q", reasons, c.wantReasons)
			}
			if score < 0 || score > 100 {
				t.Errorf("score %d outside 0-100", score)
			}
		})
	}
}

func scoreTestClock() time.Time { return scoreTestNow }

func TestPipelineFinalizeScoresEveryRowWithoutChecks(t *testing.T) {
	s := newTestStore(t)
	jobID := newTestJob(t, s)
	p := NewPipeline(s, jobID,
		WithHTTPChecks(false),
		WithWhoisChecks(false),
		WithWaybackChecks(false),
		WithFlagChecks(false),
		WithPipelineClock(scoreTestClock),
	)
	t.Cleanup(p.Close)

	var links []models.OutboundLink
	for i := range 5 {
		links = append(links, testLink(jobID,
			fmt.Sprintf("https://seed.example.com/p%d", i),
			fmt.Sprintf("https://same.com/x%d", i), "same.com", "same.com"))
	}
	links = append(links, testLink(jobID, "https://seed.example.com/other", "https://lonely.com/y", "lonely.com", "lonely.com"))
	if err := p.ProcessLinks(context.Background(), links); err != nil {
		t.Fatalf("ProcessLinks: %v", err)
	}
	rows := queryAll(t, s, jobID)
	if len(rows) != 6 {
		t.Fatalf("rows = %d, want 6", len(rows))
	}
	for _, l := range rows {
		if l.ScoreReasons == "" {
			t.Fatalf("row %d has empty ScoreReasons", l.ID)
		}
		if l.TargetRootDomain == "same.com" {
			if l.Score != 60 {
				t.Errorf("same.com row score = %d, want 60 (base 50 + injob 5 tier +10)", l.Score)
			}
			if !strings.Contains(l.ScoreReasons, "injob=5") {
				t.Errorf("reasons %q missing injob=5", l.ScoreReasons)
			}
		} else if l.Score != 50 {
			t.Errorf("lonely.com row score = %d, want 50", l.Score)
		}
	}
}

func TestPipelineScoreIncludesWaybackAfterChecks(t *testing.T) {
	s := newTestStore(t)
	jobID := newTestJob(t, s)

	rdap := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer rdap.Close()
	var cdxRows [][]string
	cdxRows = append(cdxRows, []string{"timestamp"})
	for y := 2010; y <= 2015; y++ {
		for m := 1; m <= 12; m++ {
			cdxRows = append(cdxRows, []string{fmt.Sprintf("%04d%02d01000000", y, m)})
		}
	}
	cdx := cdxServer(t, cdxRows, nil)
	defer cdx.Close()

	p := NewPipeline(s, jobID,
		WithStatusChecker(deadStatusChecker(noNS)),
		WithWhoisChecker(NewWhoisChecker(WithRDAPEndpoint(rdap.URL), WithWhoisLimiter(fastLimiter()))),
		WithWaybackChecker(NewWaybackChecker(WithCDXEndpoint(cdx.URL), WithWaybackDelay(0), WithWaybackSleeper(noopSleeper))),
		WithCheckDelayRange(0, 0),
		WithPipelineSleeper(noopSleeper),
		WithPipelineClock(scoreTestClock),
	)
	t.Cleanup(p.Close)

	links := []models.OutboundLink{
		testLink(jobID, "https://seed.example.com/p1", "http://dead.example.com/x", "dead.example.com", "example.com"),
	}
	if err := p.ProcessLinks(context.Background(), links); err != nil {
		t.Fatalf("ProcessLinks: %v", err)
	}
	rows := queryAll(t, s, jobID)
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want 1", len(rows))
	}
	l := rows[0]
	if l.WaybackFirstSeen != "2010-01-01" || l.WaybackSnapshots != 72 {
		t.Fatalf("wayback = %q/%d, want 2010-01-01/72", l.WaybackFirstSeen, l.WaybackSnapshots)
	}
	if l.Score != 95 {
		t.Fatalf("score = %d, want 95 (50 + age20 + months15 + available10)", l.Score)
	}
	wantReasons := "age=16y;months=72;injob=1;anchor=clean;flags=none;avail=AVAILABLE"
	if l.ScoreReasons != wantReasons {
		t.Fatalf("reasons = %q, want %q", l.ScoreReasons, wantReasons)
	}
}

func TestRecheckRescoresPersistedRow(t *testing.T) {
	s := newTestStore(t)
	jobID := newTestJob(t, s)
	ctx := context.Background()
	p := NewPipeline(s, jobID,
		WithHTTPChecks(false),
		WithWhoisChecks(false),
		WithWaybackChecks(false),
		WithFlagChecks(false),
		WithPipelineClock(scoreTestClock),
	)
	t.Cleanup(p.Close)

	links := []models.OutboundLink{
		testLink(jobID, "https://seed.example.com/p1", "https://target.com/x", "target.com", "target.com"),
	}
	if err := p.ProcessLinks(ctx, links); err != nil {
		t.Fatalf("ProcessLinks: %v", err)
	}
	rows := queryAll(t, s, jobID)
	if rows[0].Score != 50 {
		t.Fatalf("initial score = %d, want 50", rows[0].Score)
	}

	changed := rows[0]
	changed.AnchorText = "casino bonus"
	if err := s.UpsertOutboundLinks(ctx, []models.OutboundLink{changed}); err != nil {
		t.Fatalf("upsert changed anchor: %v", err)
	}
	payloads, err := p.RecheckLinks(ctx, []int64{rows[0].ID})
	if err != nil {
		t.Fatalf("RecheckLinks: %v", err)
	}
	if len(payloads) != 1 {
		t.Fatalf("payloads = %d, want 1", len(payloads))
	}
	after := queryAll(t, s, jobID)
	if after[0].Score != 30 {
		t.Fatalf("rechecked score = %d, want 30 (spam anchor -20)", after[0].Score)
	}
	if !strings.Contains(after[0].ScoreReasons, "anchor=spam:casino") {
		t.Fatalf("reasons = %q, want anchor=spam:casino", after[0].ScoreReasons)
	}
}
