package checker

import (
	"context"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/url"
	"strings"
	"sync"
	"time"

	"backlink-domain-hunter/internal/models"
	"backlink-domain-hunter/internal/storage"
)

const DefaultCheckWorkers = 10

const (
	defaultCheckMinDelayMs = models.DefaultMinDelayMs
	defaultCheckMaxDelayMs = models.DefaultMaxDelayMs
	defaultHTTPDoneCap     = 4096
)

type Pipeline struct {
	store           *storage.Store
	jobID           int64
	status          *StatusChecker
	whois           *WhoisChecker
	wayback         *WaybackQueue
	ownsWayback     bool
	checkWorkers    int
	checkHTTP       bool
	checkWhois      bool
	checkWayback    bool
	checkFlags      bool
	now             func() time.Time
	sleep           func(ctx context.Context, d time.Duration) error
	minDelayMs      int
	maxDelayMs      int
	recheckObserver func(models.RecheckUpdatedPayload)
	httpDoneCap     int

	mu           sync.Mutex
	httpDone     map[string]StatusResult
	httpDoneKeys []string
	httpGates    map[string]chan struct{}
	domainGates  map[string]*sync.Mutex
	waybackDone  map[string]bool
}

type PipelineOption func(*Pipeline)

func WithStatusChecker(c *StatusChecker) PipelineOption {
	return func(p *Pipeline) {
		if c != nil {
			p.status = c
		}
	}
}

func WithWhoisChecker(c *WhoisChecker) PipelineOption {
	return func(p *Pipeline) {
		if c != nil {
			p.whois = c
		}
	}
}

func WithWaybackChecker(c *WaybackChecker) PipelineOption {
	return func(p *Pipeline) {
		if c != nil {
			if p.ownsWayback && p.wayback != nil {
				p.wayback.Close()
			}
			p.wayback = NewWaybackQueue(c)
			p.ownsWayback = true
		}
	}
}

func WithWaybackQueue(q *WaybackQueue) PipelineOption {
	return func(p *Pipeline) {
		if q != nil {
			if p.ownsWayback && p.wayback != nil {
				p.wayback.Close()
			}
			p.wayback = q
			p.ownsWayback = false
		}
	}
}

func WithCheckWorkers(n int) PipelineOption {
	return func(p *Pipeline) {
		if n > 0 {
			p.checkWorkers = n
		}
	}
}

func WithHTTPChecks(enabled bool) PipelineOption {
	return func(p *Pipeline) { p.checkHTTP = enabled }
}

func WithWhoisChecks(enabled bool) PipelineOption {
	return func(p *Pipeline) { p.checkWhois = enabled }
}

func WithWaybackChecks(enabled bool) PipelineOption {
	return func(p *Pipeline) { p.checkWayback = enabled }
}

func WithFlagChecks(enabled bool) PipelineOption {
	return func(p *Pipeline) { p.checkFlags = enabled }
}

func WithPipelineClock(now func() time.Time) PipelineOption {
	return func(p *Pipeline) {
		if now != nil {
			p.now = now
		}
	}
}

func WithPipelineSleeper(fn func(ctx context.Context, d time.Duration) error) PipelineOption {
	return func(p *Pipeline) {
		if fn != nil {
			p.sleep = fn
		}
	}
}

func WithCheckDelayRange(minMs, maxMs int) PipelineOption {
	return func(p *Pipeline) {
		if minMs >= 0 {
			p.minDelayMs = minMs
		}
		if maxMs >= 0 {
			p.maxDelayMs = maxMs
		}
		if p.maxDelayMs < p.minDelayMs {
			p.maxDelayMs = p.minDelayMs
		}
	}
}

func WithRecheckObserver(fn func(models.RecheckUpdatedPayload)) PipelineOption {
	return func(p *Pipeline) {
		if fn != nil {
			p.recheckObserver = fn
		}
	}
}

func NewPipeline(store *storage.Store, jobID int64, opts ...PipelineOption) *Pipeline {
	p := &Pipeline{
		store:        store,
		jobID:        jobID,
		status:       NewStatusChecker(),
		whois:        NewWhoisChecker(),
		checkWorkers: DefaultCheckWorkers,
		checkHTTP:    true,
		checkWhois:   true,
		checkWayback: true,
		checkFlags:   true,
		now:          time.Now,
		sleep:        ctxSleep,
		minDelayMs:   defaultCheckMinDelayMs,
		maxDelayMs:   defaultCheckMaxDelayMs,
		httpDoneCap:  defaultHTTPDoneCap,
		ownsWayback:  true,
		httpDone:     make(map[string]StatusResult),
		httpGates:    make(map[string]chan struct{}),
		domainGates:  make(map[string]*sync.Mutex),
		waybackDone:  make(map[string]bool),
	}
	p.wayback = NewWaybackQueue(NewWaybackChecker())
	for _, fn := range opts {
		fn(p)
	}
	return p
}

func (p *Pipeline) Close() {
	if p.ownsWayback && p.wayback != nil {
		p.wayback.Close()
	}
}

func (p *Pipeline) ProcessLinks(ctx context.Context, links []models.OutboundLink) error {
	if len(links) == 0 {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	for i := range links {
		if links[i].JobID == 0 {
			links[i].JobID = p.jobID
		}
		if links[i].TargetRootDomain == "" {
			links[i].TargetRootDomain = rootDomainOf(links[i].TargetHost)
		}
	}
	if err := p.store.UpsertOutboundLinks(ctx, links); err != nil {
		return fmt.Errorf("checker: persist links: %w", err)
	}

	if p.checkHTTP {
		results, err := p.httpStage(ctx, links)
		if err != nil {
			return err
		}
		for i := range links {
			if r, ok := results[links[i].TargetURL]; ok {
				applyStatus(&links[i], r)
			}
		}
		if p.checkFlags {
			if err := p.flagStage(ctx, links); err != nil {
				return err
			}
		}
		if err := p.store.UpsertOutboundLinks(ctx, links); err != nil {
			return fmt.Errorf("checker: persist HTTP results: %w", err)
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	if p.checkWhois {
		if err := p.domainStage(ctx, links); err != nil {
			return err
		}
		if err := p.store.UpsertOutboundLinks(ctx, links); err != nil {
			return fmt.Errorf("checker: persist availability results: %w", err)
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	if p.checkWayback {
		if err := p.waybackStage(ctx, links); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	if err := p.scoreStage(ctx, links); err != nil {
		return err
	}
	return p.updateLinkCounts(ctx, p.jobID)
}

func (p *Pipeline) scoreStage(ctx context.Context, links []models.OutboundLink) error {
	countsByJob := make(map[int64]map[string]int)
	now := p.now()
	for i := range links {
		l := &links[i]
		if err := ctx.Err(); err != nil {
			return err
		}
		counts, ok := countsByJob[l.JobID]
		if !ok {
			var err error
			counts, err = p.store.CountInboundByRoot(ctx, l.JobID)
			if err != nil {
				return fmt.Errorf("checker: count in-job inbound for job %d: %w", l.JobID, err)
			}
			countsByJob[l.JobID] = counts
		}
		l.Score, l.ScoreReasons = ScoreDomain(ScoreSignals{
			WaybackFirstSeen: l.WaybackFirstSeen,
			WaybackMonths:    l.WaybackSnapshots,
			InJobInbound:     counts[l.TargetRootDomain],
			AnchorText:       l.AnchorText,
			ContextText:      l.ContextText,
			Flags:            l.Flags,
			Availability:     l.DomainAvailability,
		}, now)
	}
	if err := p.store.UpsertOutboundLinks(ctx, links); err != nil {
		return fmt.Errorf("checker: persist scores: %w", err)
	}
	return nil
}

func applyStatus(l *models.OutboundLink, r StatusResult) {
	l.Status = r.Status
	l.HttpCode = r.HTTPCode
	if r.Redirected || (r.FinalURL != "" && r.FinalURL != l.TargetURL) {
		l.FinalURL = r.FinalURL
	}
	l.ErrorMessage = r.ErrorMessage
}

func (p *Pipeline) bodySnippet(ctx context.Context, rawURL string) string {
	host := rawURL
	if u, err := url.Parse(rawURL); err == nil {
		host = strings.ToLower(u.Host)
	}
	gate := p.hostGate(host)
	select {
	case gate <- struct{}{}:
	case <-ctx.Done():
		return ""
	}
	defer func() { <-gate }()
	if err := p.sleep(ctx, p.jitterDelay()); err != nil {
		return ""
	}
	return p.status.BodySnippet(ctx, rawURL)
}

func (p *Pipeline) flagStage(ctx context.Context, links []models.OutboundLink) error {
	bodies := make(map[string]string)
	for i := range links {
		l := &links[i]
		if l.Status != models.StatusActive {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		body, ok := bodies[l.TargetURL]
		if !ok {
			body = p.bodySnippet(ctx, l.TargetURL)
			bodies[l.TargetURL] = body
		}
		l.Flags = DetectFlags(l.HttpCode, body, l.FinalURL, l.TargetURL)
	}
	return nil
}

func (p *Pipeline) jitterDelay() time.Duration {
	if p.maxDelayMs <= 0 {
		return 0
	}
	span := p.maxDelayMs - p.minDelayMs + 1
	if span <= 0 {
		span = 1
	}
	return time.Duration(p.minDelayMs+rand.IntN(span)) * time.Millisecond
}

func (p *Pipeline) hostGate(host string) chan struct{} {
	p.mu.Lock()
	defer p.mu.Unlock()
	gate := p.httpGates[host]
	if gate == nil {
		gate = make(chan struct{}, 1)
		p.httpGates[host] = gate
	}
	return gate
}

func (p *Pipeline) checkOne(ctx context.Context, rawURL string) StatusResult {
	host := rawURL
	if u, err := url.Parse(rawURL); err == nil {
		host = strings.ToLower(u.Host)
	}
	gate := p.hostGate(host)
	select {
	case gate <- struct{}{}:
	case <-ctx.Done():
		return StatusResult{Status: models.StatusTimeout, ErrorMessage: "checker: " + ctx.Err().Error(), DNSHasNS: NSUnknown}
	}
	defer func() { <-gate }()
	if err := p.sleep(ctx, p.jitterDelay()); err != nil {
		return StatusResult{Status: models.StatusTimeout, ErrorMessage: "checker: " + err.Error(), DNSHasNS: NSUnknown}
	}
	return p.status.Check(ctx, rawURL)
}

func (p *Pipeline) rememberHTTP(u string, r StatusResult) {
	if _, exists := p.httpDone[u]; !exists {
		p.httpDoneKeys = append(p.httpDoneKeys, u)
	}
	p.httpDone[u] = r
	for len(p.httpDoneKeys) > p.httpDoneCap {
		oldest := p.httpDoneKeys[0]
		p.httpDoneKeys = p.httpDoneKeys[1:]
		delete(p.httpDone, oldest)
	}
}

func (p *Pipeline) InvalidateHTTPDone(urls []string) {
	if len(urls) == 0 {
		return
	}
	drop := make(map[string]struct{}, len(urls))
	for _, u := range urls {
		drop[u] = struct{}{}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	keys := p.httpDoneKeys[:0]
	for _, k := range p.httpDoneKeys {
		if _, ok := drop[k]; ok {
			delete(p.httpDone, k)
			continue
		}
		keys = append(keys, k)
	}
	p.httpDoneKeys = keys
}

func (p *Pipeline) httpStage(ctx context.Context, links []models.OutboundLink) (map[string]StatusResult, error) {
	p.mu.Lock()
	pending := make(map[string]bool)
	var unique []string
	for _, l := range links {
		if _, done := p.httpDone[l.TargetURL]; done || pending[l.TargetURL] {
			continue
		}
		pending[l.TargetURL] = true
		unique = append(unique, l.TargetURL)
	}
	p.mu.Unlock()

	results := make(map[string]StatusResult)
	var resMu sync.Mutex
	jobs := make(chan string)
	var wg sync.WaitGroup
	for i := 0; i < p.checkWorkers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for u := range jobs {
				if ctx.Err() != nil {
					continue
				}
				r := p.checkOne(ctx, u)
				resMu.Lock()
				results[u] = r
				resMu.Unlock()
			}
		}()
	}
	for _, u := range unique {
		select {
		case jobs <- u:
		case <-ctx.Done():
		}
		if ctx.Err() != nil {
			break
		}
	}
	close(jobs)
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	p.mu.Lock()
	for u, r := range results {
		p.rememberHTTP(u, r)
	}
	all := make(map[string]StatusResult, len(links))
	for _, l := range links {
		if r, ok := results[l.TargetURL]; ok {
			all[l.TargetURL] = r
			continue
		}
		if r, ok := p.httpDone[l.TargetURL]; ok {
			all[l.TargetURL] = r
		}
	}
	p.mu.Unlock()
	return all, nil
}

func (p *Pipeline) domainGate(root string) *sync.Mutex {
	p.mu.Lock()
	defer p.mu.Unlock()
	gate := p.domainGates[root]
	if gate == nil {
		gate = &sync.Mutex{}
		p.domainGates[root] = gate
	}
	return gate
}

func (p *Pipeline) resolveRoot(ctx context.Context, root string, dnsHasNS int) (models.DomainAvailability, error) {
	cache, fresh, err := p.store.GetDomainIntelCache(ctx, root)
	if err != nil {
		return models.AvailUnchecked, fmt.Errorf("checker: read domain cache %s: %w", root, err)
	}
	if fresh {
		return cache.DomainAvailability, nil
	}
	gate := p.domainGate(root)
	gate.Lock()
	defer gate.Unlock()
	cache, fresh, err = p.store.GetDomainIntelCache(ctx, root)
	if err != nil {
		return models.AvailUnchecked, fmt.Errorf("checker: read domain cache %s: %w", root, err)
	}
	if fresh {
		return cache.DomainAvailability, nil
	}
	res, err := p.whois.CheckDomain(ctx, DomainCheck{
		RootDomain: root,
		LinkStatus: models.StatusDeadDomain,
		DNSHasNS:   dnsHasNS,
	})
	if err != nil {
		return models.AvailUnchecked, fmt.Errorf("checker: availability check %s: %w", root, err)
	}
	entry := storage.DomainIntel{
		RootDomain:         root,
		DNSHasNS:           dnsHasNS,
		DomainAvailability: res.Availability,
		WhoisSource:        res.Source,
		WaybackFirstSeen:   cache.WaybackFirstSeen,
		WaybackSnapshots:   cache.WaybackSnapshots,
		CheckedAt:          p.now(),
	}
	if err := p.store.SetDomainIntelCache(ctx, entry); err != nil {
		return models.AvailUnchecked, fmt.Errorf("checker: write domain cache %s: %w", root, err)
	}
	return res.Availability, nil
}

func (p *Pipeline) domainStage(ctx context.Context, links []models.OutboundLink) error {
	type rootGroup struct {
		links    []*models.OutboundLink
		hasDead  bool
		dnsHasNS int
	}
	groups := make(map[string]*rootGroup)
	for i := range links {
		l := &links[i]
		root := l.TargetRootDomain
		g := groups[root]
		if g == nil {
			g = &rootGroup{dnsHasNS: NSUnknown}
			groups[root] = g
		}
		g.links = append(g.links, l)
		if l.Status == models.StatusDeadDomain {
			g.hasDead = true
			p.mu.Lock()
			r, ok := p.httpDone[l.TargetURL]
			p.mu.Unlock()
			if ok && r.DeadVerified && r.DNSHasNS == NSAbsent {
				g.dnsHasNS = NSAbsent
			}
		}
	}

	for root, g := range groups {
		if !g.hasDead {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		avail, err := p.resolveRoot(ctx, root, g.dnsHasNS)
		if err != nil {
			return err
		}
		for _, l := range g.links {
			if l.Status == models.StatusDeadDomain {
				l.DomainAvailability = avail
			}
		}
	}
	return nil
}

func (p *Pipeline) waybackStage(ctx context.Context, links []models.OutboundLink) error {
	rootLinks := make(map[string][]*models.OutboundLink)
	for i := range links {
		l := &links[i]
		if WaybackEligible(l.Status, l.DomainAvailability) {
			rootLinks[l.TargetRootDomain] = append(rootLinks[l.TargetRootDomain], l)
		}
	}
	p.mu.Lock()
	for root := range rootLinks {
		if p.waybackDone[root] {
			delete(rootLinks, root)
		} else {
			p.waybackDone[root] = true
		}
	}
	p.mu.Unlock()

	for root, group := range rootLinks {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := p.wayback.Enqueue(ctx, root, func(ctx context.Context, res WaybackResult) {
			p.applyWayback(ctx, root, group, res)
		})
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			slog.WarnContext(ctx, "checker: wayback enqueue skipped", "root", root, "error", err)
		}
	}
	return ctx.Err()
}

func (p *Pipeline) applyWayback(ctx context.Context, root string, group []*models.OutboundLink, res WaybackResult) {
	if ctx.Err() != nil {
		return
	}
	rows := make([]models.OutboundLink, 0, len(group))
	for _, l := range group {
		l.WaybackFirstSeen = res.FirstSeen
		l.WaybackSnapshots = res.Months
		rows = append(rows, *l)
	}
	if err := p.store.UpsertOutboundLinks(ctx, rows); err != nil {
		slog.WarnContext(ctx, "checker: persist wayback results failed", "root", root, "error", err)
		return
	}
	cache, _, err := p.store.GetDomainIntelCache(ctx, root)
	if err != nil {
		slog.WarnContext(ctx, "checker: read domain cache for wayback failed", "root", root, "error", err)
		return
	}
	if cache.RootDomain == "" {
		return
	}
	cache.WaybackFirstSeen = res.FirstSeen
	cache.WaybackSnapshots = res.Months
	if err := p.store.SetDomainIntelCache(ctx, cache); err != nil {
		slog.WarnContext(ctx, "checker: persist wayback cache failed", "root", root, "error", err)
	}
}

func (p *Pipeline) RecheckLinks(ctx context.Context, linkIDs []int64) ([]models.RecheckUpdatedPayload, error) {
	links, err := p.store.GetLinksByIDs(ctx, linkIDs)
	if err != nil {
		return nil, fmt.Errorf("checker: load links for recheck: %w", err)
	}
	payloads := make([]models.RecheckUpdatedPayload, 0, len(links))
	if len(links) == 0 {
		return payloads, nil
	}
	jobs := make(map[int64]bool)
	countsByJob := make(map[int64]map[string]int)
	for i := range links {
		if err := ctx.Err(); err != nil {
			return payloads, err
		}
		l := &links[i]
		jobs[l.JobID] = true
		if l.TargetRootDomain == "" {
			l.TargetRootDomain = rootDomainOf(l.TargetHost)
		}

		var httpRes StatusResult
		haveHTTP := false
		if p.checkHTTP {
			httpRes = p.checkOne(ctx, l.TargetURL)
			haveHTTP = true
			applyStatus(l, httpRes)
			if p.checkFlags && l.Status == models.StatusActive {
				body := p.bodySnippet(ctx, l.TargetURL)
				l.Flags = DetectFlags(l.HttpCode, body, l.FinalURL, l.TargetURL)
			}
			if l.JobID == p.jobID {
				p.mu.Lock()
				p.rememberHTTP(l.TargetURL, httpRes)
				p.mu.Unlock()
			}
		}

		if p.checkWhois {
			avail, err := p.recheckAvailability(ctx, l, httpRes, haveHTTP)
			if err != nil {
				return payloads, err
			}
			l.DomainAvailability = avail
		}

		if p.checkWayback && WaybackEligible(l.Status, l.DomainAvailability) {
			group := []*models.OutboundLink{l}
			err := p.wayback.Enqueue(ctx, l.TargetRootDomain, func(ctx context.Context, res WaybackResult) {
				p.applyWayback(ctx, l.TargetRootDomain, group, res)
			})
			if err != nil && ctx.Err() != nil {
				return payloads, ctx.Err()
			}
		}

		counts, ok := countsByJob[l.JobID]
		if !ok {
			var err error
			counts, err = p.store.CountInboundByRoot(ctx, l.JobID)
			if err != nil {
				return payloads, fmt.Errorf("checker: count in-job inbound for job %d: %w", l.JobID, err)
			}
			countsByJob[l.JobID] = counts
		}
		l.Score, l.ScoreReasons = ScoreDomain(ScoreSignals{
			WaybackFirstSeen: l.WaybackFirstSeen,
			WaybackMonths:    l.WaybackSnapshots,
			InJobInbound:     counts[l.TargetRootDomain],
			AnchorText:       l.AnchorText,
			ContextText:      l.ContextText,
			Flags:            l.Flags,
			Availability:     l.DomainAvailability,
		}, p.now())
		if err := p.store.UpsertOutboundLinks(ctx, []models.OutboundLink{*l}); err != nil {
			return payloads, fmt.Errorf("checker: persist recheck %d: %w", l.ID, err)
		}
		payload := models.RecheckUpdatedPayload{
			LinkID:             l.ID,
			Status:             l.Status,
			DomainAvailability: l.DomainAvailability,
			HttpCode:           l.HttpCode,
			WaybackFirstSeen:   l.WaybackFirstSeen,
		}
		payloads = append(payloads, payload)
		if p.recheckObserver != nil {
			p.recheckObserver(payload)
		}
	}
	for jobID := range jobs {
		if err := p.updateLinkCounts(ctx, jobID); err != nil {
			return payloads, err
		}
	}
	return payloads, ctx.Err()
}

func (p *Pipeline) recheckAvailability(ctx context.Context, l *models.OutboundLink, httpRes StatusResult, haveHTTP bool) (models.DomainAvailability, error) {
	root := l.TargetRootDomain
	cache, _, err := p.store.GetDomainIntelCache(ctx, root)
	if err != nil {
		return models.AvailUnchecked, fmt.Errorf("checker: read domain cache %s: %w", root, err)
	}
	dnsHasNS := NSUnknown
	if haveHTTP && httpRes.DeadVerified {
		dnsHasNS = httpRes.DNSHasNS
	}
	res, err := p.whois.CheckDomain(ctx, DomainCheck{
		RootDomain: root,
		LinkStatus: l.Status,
		DNSHasNS:   dnsHasNS,
	})
	if err != nil {
		return models.AvailUnchecked, fmt.Errorf("checker: recheck availability %s: %w", root, err)
	}
	entry := storage.DomainIntel{
		RootDomain:         root,
		DNSHasNS:           dnsHasNS,
		DomainAvailability: res.Availability,
		WhoisSource:        res.Source,
		WaybackFirstSeen:   cache.WaybackFirstSeen,
		WaybackSnapshots:   cache.WaybackSnapshots,
		CheckedAt:          p.now(),
	}
	if err := p.store.SetDomainIntelCache(ctx, entry); err != nil {
		return models.AvailUnchecked, fmt.Errorf("checker: write domain cache %s: %w", root, err)
	}
	return res.Availability, nil
}

func (p *Pipeline) updateLinkCounts(ctx context.Context, jobID int64) error {
	if err := p.store.UpdateLinkCounts(ctx, jobID); err != nil {
		return fmt.Errorf("checker: update job %d link counts: %w", jobID, err)
	}
	return nil
}
