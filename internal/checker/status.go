package checker

// status.go — HTTP status checker (docs/04 §2.5, docs/00 B12, docs/02 risk #7).
//
// Safety rules implemented here:
//   - 403/429/503 are BLOCKED_WAF, never BROKEN_404 (a WAF is not a dead link).
//   - DEAD_DOMAIN is assigned only after 2 retry rounds 1.5 s apart AND a
//     net.LookupNS verification of the root domain confirming no NS records.
//     An inconclusive NS lookup never yields DEAD_DOMAIN.
//   - REDIRECT is assigned when the 5-hop redirect ceiling is hit (the last
//     3xx code is kept), or when a 3xx response cannot be followed at all.
//   - Every network-facing dependency (HTTP client, DNS resolver, sleeper) is
//     injectable so all tests run offline (B22).

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/publicsuffix"

	"backlink-domain-hunter/internal/httpx"
	"backlink-domain-hunter/internal/models"
)

const (
	// DefaultStatusTimeout is the per-check HTTP client timeout (docs/04 §2.5).
	DefaultStatusTimeout = 10 * time.Second
	// DefaultMaxHops is the redirect ceiling; hitting it yields REDIRECT (B12).
	DefaultMaxHops = 5
	// DNSRetryDelay is the gap between DNS retry rounds (docs/04 §2.5).
	DNSRetryDelay = 1500 * time.Millisecond
	// DNSRetryRounds is how many extra attempts follow the first DNS failure.
	DNSRetryRounds = 2
	// getFallbackBodyLimit caps the GET fallback body read at 32 KB.
	getFallbackBodyLimit = 32 << 10

	// defaultUserAgent is a realistic Chrome-on-Windows UA (Chrome 120+).
	defaultUserAgent = models.UserAgent
)

// DNS NS evidence encoding, shared with storage.DomainIntel.DNSHasNS.
const (
	NSUnknown = -1 // NS records were not queried
	NSAbsent  = 0  // LookupNS confirmed the root has no NS records
	NSPresent = 1  // LookupNS confirmed NS records exist
)

// StatusResult is the outcome of one HTTP check.
type StatusResult struct {
	Status       models.LinkStatus
	HTTPCode     int
	FinalURL     string // last URL actually reached (equals target when no redirect)
	Redirected   bool   // true when any redirect hop occurred, even A→B→A chains
	ErrorMessage string
	// DNSHasNS carries the NS evidence gathered during DNS verification:
	// NSUnknown unless the DNS retry chain ran.
	DNSHasNS int
	// DeadVerified is true only when Status is DEAD_DOMAIN assigned after the
	// full retry-2 + LookupNS chain. It is the evidence B15 requires before
	// any RDAP/WHOIS result may become AVAILABLE.
	DeadVerified bool
}

type redirectCtxKey struct{}

type redirectFlag struct{ redirected bool }

// StatusChecker checks the HTTP status of a target URL. Construct with
// NewStatusChecker; the zero value is not usable.
type StatusChecker struct {
	client        *http.Client
	timeout       time.Duration
	maxHops       int
	dnsRetryDelay time.Duration
	userAgent     string
	lookupNS      func(ctx context.Context, domain string) ([]*net.NS, error)
	sleep         func(ctx context.Context, d time.Duration) error

	canaryMu    sync.Mutex
	canaryCache map[string]bool
}

// StatusOption customizes a StatusChecker (B22: everything injectable).
type StatusOption func(*StatusChecker)

// WithStatusHTTPClient injects the HTTP client. Its CheckRedirect is replaced
// with the hop-ceiling policy and a zero Timeout is set to the checker
// timeout; the caller's client value is copied, not mutated.
func WithStatusHTTPClient(c *http.Client) StatusOption {
	return func(s *StatusChecker) {
		if c != nil {
			cp := *c
			s.client = &cp
		}
	}
}

func WithStatusStandardTransport() StatusOption {
	return func(s *StatusChecker) {
		s.client = &http.Client{}
	}
}

// WithStatusTimeout overrides the 10 s per-check timeout. Values <= 0 are ignored.
func WithStatusTimeout(d time.Duration) StatusOption {
	return func(s *StatusChecker) {
		if d > 0 {
			s.timeout = d
		}
	}
}

// WithMaxHops overrides the redirect ceiling (default 5). Values <= 0 are ignored.
func WithMaxHops(n int) StatusOption {
	return func(s *StatusChecker) {
		if n > 0 {
			s.maxHops = n
		}
	}
}

// WithDNSRetryDelay overrides the 1.5 s gap between DNS retry rounds.
// Values <= 0 are ignored. Intended for tests.
func WithDNSRetryDelay(d time.Duration) StatusOption {
	return func(s *StatusChecker) {
		if d > 0 {
			s.dnsRetryDelay = d
		}
	}
}

// WithLookupNS injects the DNS NS resolver used to verify DEAD_DOMAIN.
// Defaults to net.DefaultResolver.LookupNS.
func WithLookupNS(fn func(ctx context.Context, domain string) ([]*net.NS, error)) StatusOption {
	return func(s *StatusChecker) {
		if fn != nil {
			s.lookupNS = fn
		}
	}
}

// WithSleeper injects the ctx-aware sleeper used between DNS retry rounds.
// Defaults to a timer-based sleep that aborts on ctx cancellation.
func WithSleeper(fn func(ctx context.Context, d time.Duration) error) StatusOption {
	return func(s *StatusChecker) {
		if fn != nil {
			s.sleep = fn
		}
	}
}

// WithUserAgent overrides the realistic Chrome UA.
func WithUserAgent(ua string) StatusOption {
	return func(s *StatusChecker) {
		if ua != "" {
			s.userAgent = ua
		}
	}
}

// NewStatusChecker builds a checker with the spec defaults: 10 s timeout,
// 5-hop redirect ceiling, HEAD-first with GET fallback, DNS retry 2 rounds
// 1.5 s apart plus LookupNS verification.
func NewStatusChecker(opts ...StatusOption) *StatusChecker {
	s := &StatusChecker{
		timeout:       DefaultStatusTimeout,
		maxHops:       DefaultMaxHops,
		dnsRetryDelay: DNSRetryDelay,
		userAgent:     defaultUserAgent,
		lookupNS:      net.DefaultResolver.LookupNS,
		sleep:         ctxSleep,
		canaryCache:   make(map[string]bool),
	}
	for _, fn := range opts {
		fn(s)
	}
	if s.client == nil {
		s.client = &http.Client{Transport: httpx.NewChromeTransport()}
	}
	if s.client.Timeout <= 0 {
		s.client.Timeout = s.timeout
	}
	s.client.CheckRedirect = s.checkRedirect
	return s
}

// ctxSleep is the default sleeper: it waits d or aborts on ctx cancellation.
func ctxSleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// checkRedirect follows at most maxHops redirects. When the ceiling is hit it
// returns http.ErrUseLastResponse so the last 3xx response surfaces and maps
// to REDIRECT with its code preserved (B12).
func (s *StatusChecker) checkRedirect(req *http.Request, via []*http.Request) error {
	if flag, ok := req.Context().Value(redirectCtxKey{}).(*redirectFlag); ok {
		flag.redirected = true
	}
	if len(via) > s.maxHops {
		return http.ErrUseLastResponse
	}
	return nil
}

// Check runs the full status check for rawURL. It never returns an error:
// every failure mode is folded into a safe LinkStatus (TIMEOUT, SERVER_5XX,
// BROKEN_404 or the verified DEAD_DOMAIN). Cancellation of ctx aborts retries.
func (s *StatusChecker) Check(ctx context.Context, rawURL string) StatusResult {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return StatusResult{
			Status:       models.StatusBlockedWAF,
			ErrorMessage: fmt.Sprintf("checker: invalid target URL %q", rawURL),
			DNSHasNS:     NSUnknown,
		}
	}
	root := rootDomainOf(u.Hostname())

	timeoutRetried := false
	for {
		if err := ctx.Err(); err != nil {
			return StatusResult{Status: models.StatusTimeout, ErrorMessage: "checker: " + err.Error(), DNSHasNS: NSUnknown}
		}
		resp, err := s.attempt(ctx, rawURL)
		if err == nil {
			return s.mapResponse(resp, rawURL)
		}
		if ctx.Err() != nil {
			return StatusResult{Status: models.StatusTimeout, ErrorMessage: "checker: " + ctx.Err().Error(), DNSHasNS: NSUnknown}
		}
		if isDNSNotFound(err) {
			return s.dnsVerifyChain(ctx, rawURL, root, err)
		}
		if isTimeoutErr(err) {
			if !timeoutRetried {
				timeoutRetried = true // retry once (docs/04 §2.5)
				continue
			}
			return StatusResult{Status: models.StatusTimeout, ErrorMessage: err.Error(), DNSHasNS: NSUnknown}
		}
		// Other transport failures (connection refused, TLS errors, ...):
		// the host resolved, so this is never DEAD_DOMAIN and never proof of
		// a broken page. SERVER_5XX keeps it out of every AVAILABLE path.
		return StatusResult{Status: models.StatusServerErr, ErrorMessage: err.Error(), DNSHasNS: NSUnknown}
	}
}

// attempt performs HEAD first; on 405/403/501 it falls back to GET, reads at
// most the first 32 KB of the body and closes it immediately.
func (s *StatusChecker) attempt(ctx context.Context, rawURL string) (*http.Response, error) {
	ctx = context.WithValue(ctx, redirectCtxKey{}, &redirectFlag{})
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, rawURL, nil)
	if err != nil {
		return nil, err
	}
	s.setHeaders(req)
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	switch resp.StatusCode {
	case http.StatusMethodNotAllowed, http.StatusForbidden, http.StatusNotImplemented:
		resp.Body.Close()
		getReq, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		if err != nil {
			return nil, err
		}
		s.setHeaders(getReq)
		getResp, err := s.client.Do(getReq)
		if err != nil {
			return nil, err
		}
		// Read only the first 32 KB, then close immediately (bandwidth cap).
		_, _ = io.CopyN(io.Discard, getResp.Body, getFallbackBodyLimit)
		getResp.Body.Close()
		return getResp, nil
	default:
		resp.Body.Close()
		return resp, nil
	}
}

func (s *StatusChecker) setHeaders(req *http.Request) {
	models.ApplyBrowserHeaders(req.Header)
	req.Header.Set("User-Agent", s.userAgent)
}

func (s *StatusChecker) BodySnippet(ctx context.Context, rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return ""
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return ""
	}
	s.setHeaders(req)
	resp, err := s.client.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return ""
	}
	buf, _ := io.ReadAll(io.LimitReader(resp.Body, getFallbackBodyLimit))
	return string(buf)
}

// dnsVerifyChain runs after the first DNS not-found failure: 2 retry rounds
// dnsRetryDelay apart, then net.LookupNS(root). DEAD_DOMAIN requires both the
// persistent not-found failure and confirmed absence of NS records (B15).
func (s *StatusChecker) dnsVerifyChain(ctx context.Context, rawURL, root string, firstErr error) StatusResult {
	lastErr := firstErr
	for round := 0; round < DNSRetryRounds; round++ {
		if err := s.sleep(ctx, s.dnsRetryDelay); err != nil {
			return StatusResult{Status: models.StatusTimeout, ErrorMessage: "checker: DNS retry aborted: " + err.Error(), DNSHasNS: NSUnknown}
		}
		resp, err := s.attempt(ctx, rawURL)
		if err == nil {
			return s.mapResponse(resp, rawURL)
		}
		lastErr = err
		if ctx.Err() != nil {
			return StatusResult{Status: models.StatusTimeout, ErrorMessage: "checker: " + ctx.Err().Error(), DNSHasNS: NSUnknown}
		}
	}
	if !isDNSNotFound(lastErr) {
		// The failure changed shape during retries; without a persistent
		// not-found answer there is no DEAD_DOMAIN evidence.
		if isTimeoutErr(lastErr) {
			return StatusResult{Status: models.StatusTimeout, ErrorMessage: lastErr.Error(), DNSHasNS: NSUnknown}
		}
		return StatusResult{Status: models.StatusServerErr, ErrorMessage: lastErr.Error(), DNSHasNS: NSUnknown}
	}

	ns, err := s.lookupNS(ctx, root)
	switch {
	case err == nil && len(ns) > 0:
		// Root domain is alive; only the specific host is gone. Not DEAD_DOMAIN.
		return StatusResult{
			Status:       models.StatusBrokenPage,
			ErrorMessage: fmt.Sprintf("checker: host NXDOMAIN but root %s has NS records: %v", root, lastErr),
			DNSHasNS:     NSPresent,
		}
	case (err == nil && len(ns) == 0) || isDNSNotFound(err):
		if !s.dnsCanaryOK(ctx, root) {
			return StatusResult{
				Status:       models.StatusTimeout,
				ErrorMessage: fmt.Sprintf("checker: DNS canary for %s absent; resolver suspected broken, refusing DEAD_DOMAIN for %s: %v", canaryDomain(root), root, lastErr),
				DNSHasNS:     NSUnknown,
			}
		}
		return StatusResult{
			Status:       models.StatusDeadDomain,
			ErrorMessage: fmt.Sprintf("checker: DNS not found after %d retries and LookupNS(%s) confirmed no NS: %v", DNSRetryRounds, root, lastErr),
			DNSHasNS:     NSAbsent,
			DeadVerified: true,
		}
	default:
		// NS lookup inconclusive (timeout, SERVFAIL, ...): never DEAD_DOMAIN.
		return StatusResult{
			Status:       models.StatusTimeout,
			ErrorMessage: fmt.Sprintf("checker: DNS verification inconclusive for %s: %v", root, err),
			DNSHasNS:     NSUnknown,
		}
	}
}

func canaryDomain(root string) string {
	if suffix, _ := publicsuffix.PublicSuffix(root); suffix != "" {
		return suffix
	}
	if i := strings.LastIndex(root, "."); i >= 0 && i < len(root)-1 {
		return root[i+1:]
	}
	return root
}

func (s *StatusChecker) dnsCanaryOK(ctx context.Context, root string) bool {
	domain := canaryDomain(root)
	s.canaryMu.Lock()
	cached, ok := s.canaryCache[domain]
	s.canaryMu.Unlock()
	if ok {
		return cached
	}
	ns, err := s.lookupNS(ctx, domain)
	present := err == nil && len(ns) > 0
	s.canaryMu.Lock()
	s.canaryCache[domain] = present
	s.canaryMu.Unlock()
	return present
}

// mapResponse maps the FINAL response after redirects (B12).
func (s *StatusChecker) mapResponse(resp *http.Response, targetURL string) StatusResult {
	final := targetURL
	redirected := false
	if resp.Request != nil && resp.Request.URL != nil {
		final = resp.Request.URL.String()
		if flag, ok := resp.Request.Context().Value(redirectCtxKey{}).(*redirectFlag); ok {
			redirected = flag.redirected
		}
	}
	if final != targetURL {
		redirected = true
	}
	return StatusResult{
		Status:     mapHTTPCode(resp.StatusCode),
		HTTPCode:   resp.StatusCode,
		FinalURL:   final,
		Redirected: redirected,
		DNSHasNS:   NSUnknown,
	}
}

// mapHTTPCode maps a final HTTP code to a LinkStatus. Unknown 4xx codes map
// to BLOCKED_WAF (conservative: an unknown client error is not proof of a
// broken page); unknown 5xx to SERVER_5XX; unfollowable 3xx to REDIRECT.
func mapHTTPCode(code int) models.LinkStatus {
	switch {
	case code >= 200 && code <= 299:
		return models.StatusActive
	case code == http.StatusNotFound || code == http.StatusGone:
		return models.StatusBrokenPage
	case code == http.StatusForbidden || code == http.StatusTooManyRequests || code == http.StatusServiceUnavailable:
		return models.StatusBlockedWAF
	case code == http.StatusInternalServerError || code == http.StatusBadGateway || code == http.StatusGatewayTimeout:
		return models.StatusServerErr
	case code >= 500:
		return models.StatusServerErr
	case code >= 400:
		return models.StatusBlockedWAF
	case code >= 300:
		// Reached only when the hop ceiling stopped the chain (B12) or the
		// 3xx carried no followable Location.
		return models.StatusRedirect
	default:
		return models.StatusServerErr
	}
}

// isDNSNotFound reports whether err is a DNS not-found failure.
func isDNSNotFound(err error) bool {
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return dnsErr.IsNotFound
	}
	return strings.Contains(err.Error(), "no such host")
}

// isTimeoutErr reports whether err is a timeout (deadline or net.Error).
func isTimeoutErr(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}

// rootDomainOf extracts the eTLD+1 of a host (B20, risk #1): lowercase, port
// stripped, IP passthrough, publicsuffix.EffectiveTLDPlusOne with host
// fallback. Never compares hosts by stripping "www.".
func rootDomainOf(host string) string {
	host = strings.ToLower(strings.TrimSpace(host))
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	if net.ParseIP(host) != nil {
		return host
	}
	if root, err := publicsuffix.EffectiveTLDPlusOne(host); err == nil {
		return root
	}
	return host
}
