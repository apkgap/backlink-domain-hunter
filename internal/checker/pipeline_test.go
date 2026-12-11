package checker

// pipeline_test.go — offline end-to-end proofs for the intelligence pipeline
// (docs/00 M3 gate, B7/B19/B26, risks #6/#7/#11). Storage is a real SQLite
// store in a temp dir; every network endpoint is httptest, a fake TCP WHOIS
// listener, or an injected transport/DNS mock.

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/publicsuffix"

	"backlink-domain-hunter/internal/models"
	"backlink-domain-hunter/internal/storage"
)

func newTestStore(t *testing.T) *storage.Store {
	t.Helper()
	s, err := storage.Open(filepath.Join(t.TempDir(), "test.db"),
		storage.WithFlushInterval(5*time.Millisecond))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func newTestJob(t *testing.T, s *storage.Store) int64 {
	t.Helper()
	id, err := s.CreateJob(context.Background(), models.ScanConfig{
		SeedURLs: []string{"https://seed.example.com/"},
	})
	if err != nil {
		t.Fatalf("create job: %v", err)
	}
	return id
}

// deadStatusChecker simulates a host whose DNS never resolves, with an
// injectable NS verification outcome. No real DNS or HTTP happens.
func deadStatusChecker(nsFn func(ctx context.Context, domain string) ([]*net.NS, error)) *StatusChecker {
	rt := roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		return nil, dnsNotFoundErr(r.URL.Hostname())
	})
	return NewStatusChecker(
		WithStatusHTTPClient(&http.Client{Transport: rt}),
		WithLookupNS(nsFn),
		WithSleeper(noopSleeper),
	)
}

// noNS confirms the root has no NS records (verified-dead evidence) while the
// TLD canary (a bare public suffix) still resolves, so the resolver is trusted.
func noNS(ctx context.Context, domain string) ([]*net.NS, error) {
	if suffix, _ := publicsuffix.PublicSuffix(domain); suffix == domain {
		return []*net.NS{{Host: "ns1." + domain + "."}}, nil
	}
	return nil, dnsNotFoundErr(domain)
}

func testLink(jobID int64, sourceURL, targetURL, host, root string) models.OutboundLink {
	return models.OutboundLink{
		JobID:            jobID,
		SourceRootDomain: "example.com",
		SourceURL:        sourceURL,
		TargetHost:       host,
		TargetRootDomain: root,
		TargetURL:        targetURL,
		AnchorText:       "anchor",
		Placement:        models.PlacementContent,
		LinkType:         "dofollow",
	}
}

func queryAll(t *testing.T, s *storage.Store, jobID int64) []models.OutboundLink {
	t.Helper()
	page, err := s.QueryLinks(context.Background(), models.LinkFilter{JobID: jobID, PageSize: 100})
	if err != nil {
		t.Fatalf("query links: %v", err)
	}
	return page.Items
}

func TestPipelineHTTPDedupPerJob(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	s := newTestStore(t)
	jobID := newTestJob(t, s)
	p := NewPipeline(s, jobID, WithFlagChecks(false))
	t.Cleanup(p.Close)

	// Three links share one target_url; B19 requires a single HTTP check.
	links := []models.OutboundLink{
		testLink(jobID, "https://seed.example.com/p1", srv.URL+"/a", "127.0.0.1", "example.com"),
		testLink(jobID, "https://seed.example.com/p2", srv.URL+"/a", "127.0.0.1", "example.com"),
		testLink(jobID, "https://seed.example.com/p3", srv.URL+"/a", "127.0.0.1", "example.com"),
		testLink(jobID, "https://seed.example.com/p4", srv.URL+"/b", "127.0.0.1", "example.com"),
	}
	if err := p.ProcessLinks(context.Background(), links); err != nil {
		t.Fatalf("ProcessLinks: %v", err)
	}
	if hits.Load() != 2 {
		t.Fatalf("HTTP requests = %d, want 2 (one per unique target_url)", hits.Load())
	}
	rows := queryAll(t, s, jobID)
	if len(rows) != 4 {
		t.Fatalf("rows = %d, want 4", len(rows))
	}
	for _, l := range rows {
		if l.Status != models.StatusActive {
			t.Fatalf("row %d status = %q, want ACTIVE_200", l.ID, l.Status)
		}
	}

	// A later batch in the same job reuses the in-memory result: zero requests.
	more := []models.OutboundLink{
		testLink(jobID, "https://seed.example.com/p5", srv.URL+"/a", "127.0.0.1", "example.com"),
	}
	if err := p.ProcessLinks(context.Background(), more); err != nil {
		t.Fatalf("second ProcessLinks: %v", err)
	}
	if hits.Load() != 2 {
		t.Fatalf("HTTP requests after second batch = %d, want still 2 (B19 dedup)", hits.Load())
	}
	if rows := queryAll(t, s, jobID); len(rows) != 5 {
		t.Fatalf("rows = %d, want 5", len(rows))
	}
}

func TestPipelineFreshCacheCausesZeroRequests(t *testing.T) {
	s := newTestStore(t)
	jobID := newTestJob(t, s)
	ctx := context.Background()

	// Fresh cache entry: AVAILABLE, verified dead, checked now.
	err := s.SetDomainIntelCache(ctx, storage.DomainIntel{
		RootDomain:         "example.com",
		DNSHasNS:           NSAbsent,
		DomainAvailability: models.AvailAvailable,
		WhoisSource:        WhoisSourceRDAP,
		CheckedAt:          time.Now(),
	})
	if err != nil {
		t.Fatal(err)
	}

	var rdapHits atomic.Int32
	rdap := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rdapHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer rdap.Close()
	fake := startFakeWhois(t, "Domain Name: example.com\n")

	p := NewPipeline(s, jobID,
		WithStatusChecker(deadStatusChecker(noNS)),
		WithWhoisChecker(NewWhoisChecker(
			WithRDAPEndpoint(rdap.URL),
			WithTHWhoisServer(fake.addr),
			WithWhoisLimiter(fastLimiter()),
		)),
		WithWaybackChecks(false),
	)
	t.Cleanup(p.Close)

	links := []models.OutboundLink{
		testLink(jobID, "https://seed.example.com/p1", "http://dead.example.com/x", "dead.example.com", "example.com"),
	}
	if err := p.ProcessLinks(ctx, links); err != nil {
		t.Fatalf("ProcessLinks: %v", err)
	}
	if rdapHits.Load() != 0 || fake.count.Load() != 0 {
		t.Fatalf("fresh cache still fired network checks: RDAP=%d WHOIS=%d (B7 violation)", rdapHits.Load(), fake.count.Load())
	}
	rows := queryAll(t, s, jobID)
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want 1", len(rows))
	}
	if rows[0].Status != models.StatusDeadDomain || rows[0].DomainAvailability != models.AvailAvailable {
		t.Fatalf("row = %q/%q, want DEAD_DOMAIN/AVAILABLE from cache", rows[0].Status, rows[0].DomainAvailability)
	}
}

func TestPipelineStaleCacheRefiresOnce(t *testing.T) {
	s := newTestStore(t)
	jobID := newTestJob(t, s)
	ctx := context.Background()

	// Stale entry (25 h old): must be re-verified, Wayback fields reused.
	err := s.SetDomainIntelCache(ctx, storage.DomainIntel{
		RootDomain:         "example.com",
		DNSHasNS:           NSAbsent,
		DomainAvailability: models.AvailAvailable,
		WhoisSource:        WhoisSourceRDAP,
		WaybackFirstSeen:   "2015-03-10",
		WaybackSnapshots:   2,
		CheckedAt:          time.Now().Add(-25 * time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}

	var rdapHits atomic.Int32
	rdap := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rdapHits.Add(1)
		w.WriteHeader(http.StatusOK) // now registered
	}))
	defer rdap.Close()

	p := NewPipeline(s, jobID,
		WithStatusChecker(deadStatusChecker(noNS)),
		WithWhoisChecker(NewWhoisChecker(WithRDAPEndpoint(rdap.URL), WithWhoisLimiter(fastLimiter()))),
		WithWaybackChecks(false),
	)
	t.Cleanup(p.Close)

	links := []models.OutboundLink{
		testLink(jobID, "https://seed.example.com/p1", "http://dead.example.com/x", "dead.example.com", "example.com"),
	}
	if err := p.ProcessLinks(ctx, links); err != nil {
		t.Fatalf("ProcessLinks: %v", err)
	}
	if rdapHits.Load() != 1 {
		t.Fatalf("stale cache fired %d RDAP queries, want exactly 1", rdapHits.Load())
	}
	rows := queryAll(t, s, jobID)
	if rows[0].DomainAvailability != models.AvailTaken {
		t.Fatalf("availability = %q, want TAKEN after re-verification", rows[0].DomainAvailability)
	}
	cache, fresh, err := s.GetDomainIntelCache(ctx, "example.com")
	if err != nil || !fresh {
		t.Fatalf("cache not refreshed: fresh=%v err=%v", fresh, err)
	}
	if cache.DomainAvailability != models.AvailTaken {
		t.Fatalf("cache availability = %q, want TAKEN", cache.DomainAvailability)
	}
	if cache.WaybackFirstSeen != "2015-03-10" || cache.WaybackSnapshots != 2 {
		t.Fatal("stale Wayback fields were not reused during re-verification")
	}
}

func TestPipelineDeadToAvailableChain(t *testing.T) {
	s := newTestStore(t)
	jobID := newTestJob(t, s)
	ctx := context.Background()

	var rdapPath string
	rdap := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rdapPath = r.URL.Path
		w.WriteHeader(http.StatusNotFound) // unregistered on an allowlisted TLD
	}))
	defer rdap.Close()
	cdx := cdxServer(t, [][]string{{"timestamp"}, {"20150310000000"}, {"20160101000000"}}, nil)
	defer cdx.Close()

	p := NewPipeline(s, jobID,
		WithStatusChecker(deadStatusChecker(noNS)),
		WithWhoisChecker(NewWhoisChecker(WithRDAPEndpoint(rdap.URL), WithWhoisLimiter(fastLimiter()))),
		WithWaybackChecker(NewWaybackChecker(WithCDXEndpoint(cdx.URL), WithWaybackDelay(0), WithWaybackSleeper(noopSleeper))),
	)
	t.Cleanup(p.Close)

	links := []models.OutboundLink{
		testLink(jobID, "https://seed.example.com/p1", "http://dead.example.com/x", "dead.example.com", "example.com"),
	}
	if err := p.ProcessLinks(ctx, links); err != nil {
		t.Fatalf("ProcessLinks: %v", err)
	}
	if rdapPath != "/domain/example.com" {
		t.Fatalf("RDAP path = %q, want /domain/example.com", rdapPath)
	}
	rows := queryAll(t, s, jobID)
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want 1", len(rows))
	}
	l := rows[0]
	if l.Status != models.StatusDeadDomain || l.DomainAvailability != models.AvailAvailable {
		t.Fatalf("row = %q/%q, want DEAD_DOMAIN/AVAILABLE", l.Status, l.DomainAvailability)
	}
	if l.WaybackFirstSeen != "2015-03-10" || l.WaybackSnapshots != 2 {
		t.Fatalf("wayback = %q/%d, want 2015-03-10/2", l.WaybackFirstSeen, l.WaybackSnapshots)
	}
	cache, fresh, err := s.GetDomainIntelCache(ctx, "example.com")
	if err != nil || !fresh {
		t.Fatalf("cache missing/stale: fresh=%v err=%v", fresh, err)
	}
	if cache.DNSHasNS != NSAbsent || cache.DomainAvailability != models.AvailAvailable || cache.WhoisSource != WhoisSourceRDAP {
		t.Fatalf("cache = %+v, want verified-dead AVAILABLE via RDAP", cache)
	}
	if cache.WaybackFirstSeen != "2015-03-10" || cache.WaybackSnapshots != 2 {
		t.Fatal("wayback fields not persisted to the cache row")
	}
	job, err := s.GetJob(ctx, jobID)
	if err != nil {
		t.Fatal(err)
	}
	if job.TotalOutbound != 1 || job.DeadDomainCount != 1 || job.AvailableCount != 1 {
		t.Fatalf("job stats = %+v, want totals 1/1/1", job)
	}
}

func TestPipelineNonAllowlistedTLDNeverAvailable(t *testing.T) {
	s := newTestStore(t)
	jobID := newTestJob(t, s)

	var rdapHits atomic.Int32
	rdap := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rdapHits.Add(1)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer rdap.Close()

	p := NewPipeline(s, jobID,
		WithStatusChecker(deadStatusChecker(noNS)),
		WithWhoisChecker(NewWhoisChecker(WithRDAPEndpoint(rdap.URL), WithWhoisLimiter(fastLimiter()))),
		WithWaybackChecks(false),
	)
	t.Cleanup(p.Close)

	links := []models.OutboundLink{
		testLink(jobID, "https://seed.example.com/p1", "http://dead.example.m3notarealtld/x", "dead.example.m3notarealtld", "example.m3notarealtld"),
	}
	if err := p.ProcessLinks(context.Background(), links); err != nil {
		t.Fatalf("ProcessLinks: %v", err)
	}
	if rdapHits.Load() != 0 {
		t.Fatal("non-allowlisted TLD reached RDAP")
	}
	rows := queryAll(t, s, jobID)
	if rows[0].DomainAvailability == models.AvailAvailable {
		t.Fatal("false AVAILABLE on a non-allowlisted TLD (the worst bug)")
	}
	if rows[0].DomainAvailability != models.AvailManualCheck {
		t.Fatalf("availability = %q, want MANUAL_CHECK", rows[0].DomainAvailability)
	}
}

func TestPipelineThFamilyUsesTCPWhois(t *testing.T) {
	s := newTestStore(t)
	jobID := newTestJob(t, s)

	var rdapHits atomic.Int32
	rdap := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rdapHits.Add(1)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer rdap.Close()
	fake := startFakeWhois(t, `No match for "EXAMPLE.CO.TH".`)
	cdx := cdxServer(t, [][]string{{"timestamp"}}, nil)
	defer cdx.Close()

	p := NewPipeline(s, jobID,
		WithStatusChecker(deadStatusChecker(noNS)),
		WithWhoisChecker(NewWhoisChecker(
			WithRDAPEndpoint(rdap.URL),
			WithTHWhoisServer(fake.addr),
			WithWhoisLimiter(fastLimiter()),
		)),
		WithWaybackChecker(NewWaybackChecker(WithCDXEndpoint(cdx.URL), WithWaybackDelay(0), WithWaybackSleeper(noopSleeper))),
	)
	t.Cleanup(p.Close)

	links := []models.OutboundLink{
		testLink(jobID, "https://seed.example.com/p1", "http://dead.example.co.th/x", "dead.example.co.th", "example.co.th"),
	}
	if err := p.ProcessLinks(context.Background(), links); err != nil {
		t.Fatalf("ProcessLinks: %v", err)
	}
	if rdapHits.Load() != 0 {
		t.Fatal(".co.th reached RDAP (B15 violation)")
	}
	if fake.count.Load() != 1 {
		t.Fatalf(".co.th TCP WHOIS hits = %d, want 1", fake.count.Load())
	}
	rows := queryAll(t, s, jobID)
	if rows[0].DomainAvailability != models.AvailAvailable {
		t.Fatalf("availability = %q, want AVAILABLE via TCP WHOIS + verified dead", rows[0].DomainAvailability)
	}
	cache, _, err := s.GetDomainIntelCache(context.Background(), "example.co.th")
	if err != nil {
		t.Fatal(err)
	}
	if cache.WhoisSource != WhoisSourceWHOISTCP {
		t.Fatalf("cache source = %q, want WHOIS_TCP", cache.WhoisSource)
	}
}

func TestPipelineWaybackTimeoutDoesNotFailJob(t *testing.T) {
	s := newTestStore(t)
	jobID := newTestJob(t, s)

	rdap := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer rdap.Close()
	hanging := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
	}))
	defer hanging.Close()

	p := NewPipeline(s, jobID,
		WithStatusChecker(deadStatusChecker(noNS)),
		WithWhoisChecker(NewWhoisChecker(WithRDAPEndpoint(rdap.URL), WithWhoisLimiter(fastLimiter()))),
		WithWaybackChecker(NewWaybackChecker(
			WithCDXEndpoint(hanging.URL),
			WithWaybackTimeout(30*time.Millisecond),
			WithWaybackDelay(0),
			WithWaybackSleeper(noopSleeper),
		)),
	)
	t.Cleanup(p.Close)

	links := []models.OutboundLink{
		testLink(jobID, "https://seed.example.com/p1", "http://dead.example.com/x", "dead.example.com", "example.com"),
	}
	if err := p.ProcessLinks(context.Background(), links); err != nil {
		t.Fatalf("wayback timeout failed the job: %v", err)
	}
	rows := queryAll(t, s, jobID)
	if rows[0].Status != models.StatusDeadDomain || rows[0].DomainAvailability != models.AvailAvailable {
		t.Fatalf("row = %q/%q; availability must survive a wayback timeout", rows[0].Status, rows[0].DomainAvailability)
	}
	if rows[0].WaybackFirstSeen != "" || rows[0].WaybackSnapshots != 0 {
		t.Fatal("wayback fields populated despite timeout")
	}
}

func TestRecheckWorksOnNonDeadRow(t *testing.T) {
	// B26: RecheckLinks must fire the availability check on ANY selected row,
	// not only DEAD_DOMAIN ones.
	s := newTestStore(t)
	jobID := newTestJob(t, s)
	ctx := context.Background()

	statusSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer statusSrv.Close()
	var rdapHits atomic.Int32
	rdap := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rdapHits.Add(1)
		w.WriteHeader(http.StatusOK) // registered
	}))
	defer rdap.Close()

	link := testLink(jobID, "https://seed.example.com/p1", statusSrv.URL+"/page", "127.0.0.1", "example.com")
	link.Status = models.StatusActive
	link.HttpCode = 200
	if err := s.UpsertOutboundLinks(ctx, []models.OutboundLink{link}); err != nil {
		t.Fatal(err)
	}
	rows := queryAll(t, s, jobID)
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want 1", len(rows))
	}

	p := NewPipeline(s, jobID,
		WithWhoisChecker(NewWhoisChecker(WithRDAPEndpoint(rdap.URL), WithWhoisLimiter(fastLimiter()))),
		WithWaybackChecks(false),
	)
	t.Cleanup(p.Close)

	payloads, err := p.RecheckLinks(ctx, []int64{rows[0].ID})
	if err != nil {
		t.Fatalf("RecheckLinks: %v", err)
	}
	if len(payloads) != 1 {
		t.Fatalf("payloads = %d, want 1", len(payloads))
	}
	if payloads[0].LinkID != rows[0].ID {
		t.Fatalf("payload LinkID = %d, want %d", payloads[0].LinkID, rows[0].ID)
	}
	if rdapHits.Load() != 1 {
		t.Fatalf("availability check fired %d times on a non-DEAD_DOMAIN row, want 1 (B26)", rdapHits.Load())
	}
	if payloads[0].DomainAvailability != models.AvailTaken || payloads[0].Status != models.StatusActive {
		t.Fatalf("payload = %+v, want ACTIVE_200/TAKEN", payloads[0])
	}
	after := queryAll(t, s, jobID)
	if after[0].DomainAvailability != models.AvailTaken {
		t.Fatalf("row availability = %q, want TAKEN persisted", after[0].DomainAvailability)
	}
}

func TestRecheckDeadRowCanBecomeAvailable(t *testing.T) {
	s := newTestStore(t)
	jobID := newTestJob(t, s)
	ctx := context.Background()

	rdap := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer rdap.Close()
	cdx := cdxServer(t, [][]string{{"timestamp"}, {"20120601000000"}}, nil)
	defer cdx.Close()

	link := testLink(jobID, "https://seed.example.com/p1", "http://dead.example.com/x", "dead.example.com", "example.com")
	link.Status = models.StatusDeadDomain
	if err := s.UpsertOutboundLinks(ctx, []models.OutboundLink{link}); err != nil {
		t.Fatal(err)
	}
	rows := queryAll(t, s, jobID)

	p := NewPipeline(s, jobID,
		WithStatusChecker(deadStatusChecker(noNS)),
		WithWhoisChecker(NewWhoisChecker(WithRDAPEndpoint(rdap.URL), WithWhoisLimiter(fastLimiter()))),
		WithWaybackChecker(NewWaybackChecker(WithCDXEndpoint(cdx.URL), WithWaybackDelay(0), WithWaybackSleeper(noopSleeper))),
	)
	t.Cleanup(p.Close)

	payloads, err := p.RecheckLinks(ctx, []int64{rows[0].ID})
	if err != nil {
		t.Fatalf("RecheckLinks: %v", err)
	}
	if len(payloads) != 1 || payloads[0].DomainAvailability != models.AvailAvailable {
		t.Fatalf("payloads = %+v, want one AVAILABLE", payloads)
	}
	if payloads[0].WaybackFirstSeen != "2012-06-01" {
		t.Fatalf("WaybackFirstSeen = %q, want 2012-06-01", payloads[0].WaybackFirstSeen)
	}
}

func TestRecheckForceFreshIgnoresCache(t *testing.T) {
	s := newTestStore(t)
	jobID := newTestJob(t, s)
	ctx := context.Background()

	if err := s.SetDomainIntelCache(ctx, storage.DomainIntel{
		RootDomain:         "example.com",
		DNSHasNS:           NSAbsent,
		DomainAvailability: models.AvailAvailable,
		WhoisSource:        WhoisSourceRDAP,
		CheckedAt:          time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	statusSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer statusSrv.Close()
	var rdapHits atomic.Int32
	rdap := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rdapHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer rdap.Close()

	link := testLink(jobID, "https://seed.example.com/p1", statusSrv.URL+"/page", "127.0.0.1", "example.com")
	link.Status = models.StatusActive
	if err := s.UpsertOutboundLinks(ctx, []models.OutboundLink{link}); err != nil {
		t.Fatal(err)
	}
	rows := queryAll(t, s, jobID)

	p := NewPipeline(s, jobID,
		WithStatusChecker(NewStatusChecker(WithStatusHTTPClient(statusSrv.Client()))),
		WithWhoisChecker(NewWhoisChecker(WithRDAPEndpoint(rdap.URL), WithWhoisHTTPClient(rdap.Client()), WithWhoisLimiter(fastLimiter()))),
		WithWaybackChecks(false),
		WithFlagChecks(false),
		WithPipelineSleeper(noopSleeper),
	)
	t.Cleanup(p.Close)

	payloads, err := p.RecheckLinks(ctx, []int64{rows[0].ID})
	if err != nil {
		t.Fatal(err)
	}
	if rdapHits.Load() != 1 {
		t.Fatalf("force-fresh recheck must re-run availability despite a fresh cache (amendment G); RDAP hits = %d, want 1", rdapHits.Load())
	}
	if payloads[0].DomainAvailability != models.AvailTaken {
		t.Fatalf("availability = %q, want TAKEN from fresh RDAP 200, not the cached AVAILABLE", payloads[0].DomainAvailability)
	}
}

func TestPipelineCancellation(t *testing.T) {
	s := newTestStore(t)
	jobID := newTestJob(t, s)
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	p := NewPipeline(s, jobID)
	t.Cleanup(p.Close)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	links := []models.OutboundLink{
		testLink(jobID, "https://seed.example.com/p1", srv.URL+"/a", "127.0.0.1", "example.com"),
	}
	if err := p.ProcessLinks(ctx, links); !errors.Is(err, context.Canceled) {
		t.Fatalf("ProcessLinks with canceled ctx: err = %v, want context.Canceled", err)
	}
	if hits.Load() != 0 {
		t.Fatalf("canceled pipeline made %d requests", hits.Load())
	}
	if _, err := p.RecheckLinks(ctx, []int64{1}); !errors.Is(err, context.Canceled) {
		t.Fatalf("RecheckLinks with canceled ctx: err = %v, want context.Canceled", err)
	}
}

func TestPipelineJobStatsAndRedirect(t *testing.T) {
	s := newTestStore(t)
	jobID := newTestJob(t, s)
	ctx := context.Background()

	// One server plays three roles: 200, 404 and a 2-hop redirect chain.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
			w.WriteHeader(http.StatusOK)
		case "/missing":
			w.WriteHeader(http.StatusNotFound)
		case "/r/0":
			http.Redirect(w, r, "/r/1", http.StatusFound)
		case "/r/1":
			http.Redirect(w, r, "/done", http.StatusFound)
		case "/done":
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	rdap := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer rdap.Close()
	cdx := cdxServer(t, [][]string{{"timestamp"}}, nil)
	defer cdx.Close()

	// Transport mock: dead.example.com never resolves; everything else goes
	// to the real httptest server over loopback.
	rt := roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Hostname() == "dead.example.com" {
			return nil, dnsNotFoundErr(r.URL.Hostname())
		}
		return http.DefaultTransport.RoundTrip(r)
	})
	status := NewStatusChecker(
		WithStatusHTTPClient(&http.Client{Transport: rt}),
		WithLookupNS(noNS),
		WithSleeper(noopSleeper),
	)

	p := NewPipeline(s, jobID,
		WithStatusChecker(status),
		WithWhoisChecker(NewWhoisChecker(WithRDAPEndpoint(rdap.URL), WithWhoisLimiter(fastLimiter()))),
		WithWaybackChecker(NewWaybackChecker(WithCDXEndpoint(cdx.URL), WithWaybackDelay(0), WithWaybackSleeper(noopSleeper))),
	)
	t.Cleanup(p.Close)

	links := []models.OutboundLink{
		testLink(jobID, "https://seed.example.com/p1", srv.URL+"/ok", "127.0.0.1", "live.com"),
		testLink(jobID, "https://seed.example.com/p2", srv.URL+"/missing", "127.0.0.1", "live.com"),
		testLink(jobID, "https://seed.example.com/p3", srv.URL+"/r/0", "127.0.0.1", "live.com"),
		testLink(jobID, "https://seed.example.com/p4", "http://dead.example.com/x", "dead.example.com", "example.com"),
	}
	if err := p.ProcessLinks(ctx, links); err != nil {
		t.Fatalf("ProcessLinks: %v", err)
	}
	rows := queryAll(t, s, jobID)
	if len(rows) != 4 {
		t.Fatalf("rows = %d, want 4", len(rows))
	}
	bySource := make(map[string]models.OutboundLink)
	for _, l := range rows {
		bySource[l.SourceURL] = l
	}
	if l := bySource["https://seed.example.com/p2"]; l.Status != models.StatusBrokenPage {
		t.Fatalf("404 row status = %q, want BROKEN_404", l.Status)
	}
	if l := bySource["https://seed.example.com/p3"]; l.Status != models.StatusActive || l.FinalURL != srv.URL+"/done" {
		t.Fatalf("redirect row = %q final=%q, want ACTIVE_200 final=%s/done", l.Status, l.FinalURL, srv.URL)
	}
	if l := bySource["https://seed.example.com/p4"]; l.Status != models.StatusDeadDomain || l.DomainAvailability != models.AvailAvailable {
		t.Fatalf("dead row = %q/%q, want DEAD_DOMAIN/AVAILABLE", l.Status, l.DomainAvailability)
	}
	job, err := s.GetJob(ctx, jobID)
	if err != nil {
		t.Fatal(err)
	}
	if job.TotalOutbound != 4 || job.Broken404Count != 1 || job.DeadDomainCount != 1 || job.AvailableCount != 1 {
		t.Fatalf("job stats = total %d broken %d dead %d available %d, want 4/1/1/1",
			job.TotalOutbound, job.Broken404Count, job.DeadDomainCount, job.AvailableCount)
	}
}

func TestPipelineEmptyBatch(t *testing.T) {
	s := newTestStore(t)
	jobID := newTestJob(t, s)
	p := NewPipeline(s, jobID)
	t.Cleanup(p.Close)
	if err := p.ProcessLinks(context.Background(), nil); err != nil {
		t.Fatalf("empty batch: %v", err)
	}
}
