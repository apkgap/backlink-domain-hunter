package checker

// whois.go — RDAP / WHOIS domain availability checker (docs/04 §2.6,
// docs/00 B7/B15/B26, docs/02 risk #6).
//
// The zero-false-AVAILABLE chain:
//   - The .th family (.th, .co.th, .in.th, .or.th, .ac.th — any root ending in
//     ".th") NEVER goes through RDAP, even though the IANA snapshot now lists
//     an RDAP service for "th". It always uses raw TCP WHOIS against
//     whois.thnic.co.th (github.com/likexian/whois).
//   - RDAP is used only for TLDs in the embedded static IANA allowlist
//     (rdap_bootstrap.go). A 404 from rdap.org becomes AVAILABLE only when the
//     TLD is allowlisted AND the link is DEAD_DOMAIN verified by the status
//     checker's retry-2 + LookupNS chain (B15). Without that evidence a 404
//     degrades to MANUAL_CHECK.
//   - TCP WHOIS not-found keywords also require the same verified-dead
//     evidence before yielding AVAILABLE (docs/00 §4 "ห้ามตัด" chain:
//     retry 2 + LookupNS precedes both RDAP and TCP WHOIS). Ambiguous,
//     timed-out or unknown-TLD outcomes are always MANUAL_CHECK.
//   - B26: CheckDomain has NO internal DEAD_DOMAIN gate. The pipeline fires it
//     automatically only for DEAD_DOMAIN links; RecheckLinks may fire it for
//     any selected row. The safety gate lives in the AVAILABLE decision, not
//     in whether the function may be called.
//   - B7 (cache gating) is enforced by the caller via storage's 24 h
//     domain_intel_cache; this checker only performs the network check.

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/likexian/whois"
	"golang.org/x/time/rate"

	"backlink-domain-hunter/internal/models"
)

const (
	// DefaultRDAPEndpoint is the RDAP bootstrap redirector (docs/04 §2.6).
	DefaultRDAPEndpoint = "https://rdap.org"
	// DefaultTHWhoisServer is the authoritative TCP WHOIS for the .th family.
	DefaultTHWhoisServer = "whois.thnic.co.th"
	// WhoisRateInterval is the minimum gap between availability queries:
	// 1 request per 1.2 s, burst 1 (docs/04 §2.6).
	WhoisRateInterval = 1200 * time.Millisecond
	// DefaultWhoisTimeout bounds one RDAP HTTP query / TCP WHOIS query.
	DefaultWhoisTimeout = 15 * time.Second

	// WhoisSourceRDAP / WhoisSourceWHOISTCP are the whois_source cache values.
	WhoisSourceRDAP     = "RDAP"
	WhoisSourceWHOISTCP = "WHOIS_TCP"
)

// DomainCheck is the input to CheckDomain. LinkStatus and DNSHasNS carry the
// evidence gathered by the status checker; they gate AVAILABLE, not the call.
type DomainCheck struct {
	RootDomain string
	LinkStatus models.LinkStatus
	// DNSHasNS uses the shared encoding: NSUnknown (-1), NSAbsent (0,
	// confirmed by LookupNS), NSPresent (1).
	DNSHasNS int
}

// AvailabilityResult is the outcome of one availability check.
type AvailabilityResult struct {
	Availability models.DomainAvailability
	Source       string // WhoisSourceRDAP | WhoisSourceWHOISTCP | "" (no query ran)
	Detail       string // human-readable reason, for logs and error_message
}

// WhoisChecker performs RDAP / TCP WHOIS availability checks. Construct with
// NewWhoisChecker; the zero value is not usable.
type WhoisChecker struct {
	rdapEndpoint  string
	thWhoisServer string
	whoisTimeout  time.Duration
	httpClient    *http.Client
	limiter       *rate.Limiter
	tcpQuery      func(domain, server string) (string, error)
}

// WhoisOption customizes a WhoisChecker (B22: everything injectable).
type WhoisOption func(*WhoisChecker)

// WithRDAPEndpoint overrides the RDAP base URL (default https://rdap.org).
// The query path is {endpoint}/domain/{rootDomain}.
func WithRDAPEndpoint(endpoint string) WhoisOption {
	return func(w *WhoisChecker) {
		if endpoint != "" {
			w.rdapEndpoint = strings.TrimRight(endpoint, "/")
		}
	}
}

// WithTHWhoisServer overrides the TCP WHOIS server for the .th family.
// Accepts "host" or "host:port" (a test listener address).
func WithTHWhoisServer(server string) WhoisOption {
	return func(w *WhoisChecker) {
		if server != "" {
			w.thWhoisServer = server
		}
	}
}

// WithWhoisHTTPClient injects the HTTP client used for RDAP queries.
func WithWhoisHTTPClient(c *http.Client) WhoisOption {
	return func(w *WhoisChecker) {
		if c != nil {
			w.httpClient = c
		}
	}
}

// WithWhoisLimiter injects the rate limiter (default 1 req / 1.2 s, burst 1).
// Tests may pass rate.NewLimiter(rate.Inf, 1) to run without waits.
func WithWhoisLimiter(l *rate.Limiter) WhoisOption {
	return func(w *WhoisChecker) {
		if l != nil {
			w.limiter = l
		}
	}
}

// WithWhoisTimeout overrides the RDAP/TCP query timeout (default 15 s).
// It rebuilds the default TCP query function; an injected WithTCPQuery wins.
func WithWhoisTimeout(d time.Duration) WhoisOption {
	return func(w *WhoisChecker) {
		if d > 0 {
			w.whoisTimeout = d
		}
	}
}

// WithTCPQuery injects the raw TCP WHOIS query function. The default uses
// github.com/likexian/whois with referrals and stats disabled.
func WithTCPQuery(fn func(domain, server string) (string, error)) WhoisOption {
	return func(w *WhoisChecker) {
		if fn != nil {
			w.tcpQuery = fn
		}
	}
}

// NewWhoisChecker builds a checker with the spec defaults.
func NewWhoisChecker(opts ...WhoisOption) *WhoisChecker {
	w := &WhoisChecker{
		rdapEndpoint:  DefaultRDAPEndpoint,
		thWhoisServer: DefaultTHWhoisServer,
		whoisTimeout:  DefaultWhoisTimeout,
		httpClient:    &http.Client{Timeout: DefaultWhoisTimeout},
		limiter:       rate.NewLimiter(rate.Every(WhoisRateInterval), 1),
	}
	for _, fn := range opts {
		fn(w)
	}
	if w.httpClient.Timeout <= 0 {
		w.httpClient.Timeout = w.whoisTimeout
	}
	if w.tcpQuery == nil {
		w.tcpQuery = defaultTCPQuery(w.whoisTimeout)
	}
	return w
}

// defaultTCPQuery builds the likexian/whois query function. Referral chasing
// and stats decoration are disabled so the response is exactly what the
// authoritative server sent (keyword parsing must not see injected text).
func defaultTCPQuery(timeout time.Duration) func(domain, server string) (string, error) {
	client := whois.NewClient().
		SetTimeout(timeout).
		SetDisableStats(true).
		SetDisableReferral(true)
	return func(domain, server string) (string, error) {
		return client.Whois(domain, server)
	}
}

// IsThFamily reports whether root belongs to the .th family that must never
// use RDAP (B15): .th, .co.th, .in.th, .or.th, .ac.th and any other ".th"
// suffix. The check runs BEFORE the allowlist lookup.
func IsThFamily(root string) bool {
	root = strings.ToLower(strings.TrimSpace(root))
	return root == "th" || strings.HasSuffix(root, ".th")
}

// CheckDomain runs one availability check. It is callable for ANY row (B26);
// the caller owns the firing decision and the B7 cache gate. Network failures
// and ambiguous answers degrade to MANUAL_CHECK inside the result; an error
// is returned only for ctx cancellation or an empty root domain.
func (w *WhoisChecker) CheckDomain(ctx context.Context, in DomainCheck) (AvailabilityResult, error) {
	root := strings.ToLower(strings.TrimSpace(in.RootDomain))
	if root == "" {
		return AvailabilityResult{Availability: models.AvailManualCheck, Detail: "checker: empty root domain"},
			fmt.Errorf("checker: empty root domain")
	}
	if err := w.limiter.Wait(ctx); err != nil {
		return AvailabilityResult{Availability: models.AvailManualCheck, Detail: "checker: " + err.Error()}, err
	}
	// B15 evidence: DEAD_DOMAIN assigned by the verified retry-2 + NS chain.
	verifiedDead := in.LinkStatus == models.StatusDeadDomain && in.DNSHasNS == NSAbsent

	if IsThFamily(root) {
		return w.checkTH(ctx, root, verifiedDead), nil
	}
	tld := tldOf(root)
	if !IsRDAPAllowed(tld) {
		// Unknown / non-RDAP TLD: never AVAILABLE, never guess (risk #6).
		return AvailabilityResult{
			Availability: models.AvailManualCheck,
			Detail:       fmt.Sprintf("checker: TLD %q not in the IANA RDAP allowlist", tld),
		}, nil
	}
	return w.checkRDAP(ctx, root, verifiedDead), nil
}

// checkRDAP queries {endpoint}/domain/{root} for allowlisted TLDs.
func (w *WhoisChecker) checkRDAP(ctx context.Context, root string, verifiedDead bool) AvailabilityResult {
	u := w.rdapEndpoint + "/domain/" + root
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return AvailabilityResult{Availability: models.AvailManualCheck, Source: WhoisSourceRDAP, Detail: "checker: " + err.Error()}
	}
	req.Header.Set("User-Agent", defaultUserAgent)
	req.Header.Set("Accept", "application/rdap+json, application/json")
	resp, err := w.httpClient.Do(req)
	if err != nil {
		// Timeout / transport failure is ambiguous: MANUAL_CHECK, never AVAILABLE.
		return AvailabilityResult{Availability: models.AvailManualCheck, Source: WhoisSourceRDAP, Detail: "checker: RDAP query failed: " + err.Error()}
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))

	finalHost := ""
	if resp.Request != nil && resp.Request.URL != nil {
		finalHost = resp.Request.URL.Hostname()
	}

	switch {
	case resp.StatusCode == http.StatusOK:
		return AvailabilityResult{Availability: models.AvailTaken, Source: WhoisSourceRDAP, Detail: "RDAP 200: registered"}
	case resp.StatusCode == http.StatusNotFound:
		if verifiedDead && !strings.EqualFold(finalHost, "rdap.org") {
			return AvailabilityResult{
				Availability: models.AvailAvailable,
				Source:       WhoisSourceRDAP,
				Detail:       "RDAP 404 from authoritative registry " + finalHost + " + verified DEAD_DOMAIN (retry 2 + LookupNS)",
			}
		}
		slog.Warn("checker: RDAP 404 without authoritative provenance; refusing AVAILABLE",
			"root", root, "finalHost", finalHost, "verifiedDead", verifiedDead)
		return AvailabilityResult{
			Availability: models.AvailManualCheck,
			Source:       WhoisSourceRDAP,
			Detail:       fmt.Sprintf("RDAP 404 from %q: not an authoritative registry answer or no verified DEAD_DOMAIN evidence; refusing AVAILABLE (B15)", finalHost),
		}
	case resp.StatusCode == http.StatusTooManyRequests:
		return AvailabilityResult{Availability: models.AvailManualCheck, Source: WhoisSourceRDAP, Detail: "RDAP 429: rate limited"}
	case resp.StatusCode >= 500:
		return AvailabilityResult{Availability: models.AvailManualCheck, Source: WhoisSourceRDAP, Detail: fmt.Sprintf("RDAP %d: server error", resp.StatusCode)}
	default:
		return AvailabilityResult{Availability: models.AvailManualCheck, Source: WhoisSourceRDAP, Detail: fmt.Sprintf("RDAP %d: unexpected status", resp.StatusCode)}
	}
}

// WHOIS keyword markers (docs/04 §2.6, matched case-insensitively).
var (
	thAvailableMarkers = []string{"no match", "not found", "no entries found"}
	thTakenMarkers     = []string{"domain name:", "registrar:", "tech contact:"}
)

// checkTH queries the authoritative TCP WHOIS for the .th family.
func (w *WhoisChecker) checkTH(ctx context.Context, root string, verifiedDead bool) AvailabilityResult {
	if err := ctx.Err(); err != nil {
		return AvailabilityResult{Availability: models.AvailManualCheck, Source: WhoisSourceWHOISTCP, Detail: "checker: " + err.Error()}
	}
	type tcpResult struct {
		raw string
		err error
	}
	ch := make(chan tcpResult, 1)
	go func() {
		raw, err := w.tcpQuery(root, w.thWhoisServer)
		ch <- tcpResult{raw: raw, err: err}
	}()
	var raw string
	var err error
	select {
	case r := <-ch:
		raw, err = r.raw, r.err
	case <-ctx.Done():
		return AvailabilityResult{Availability: models.AvailManualCheck, Source: WhoisSourceWHOISTCP, Detail: "checker: " + ctx.Err().Error()}
	}
	if err != nil {
		// Timeout / connection failure: ambiguous, MANUAL_CHECK (docs/04:95).
		return AvailabilityResult{Availability: models.AvailManualCheck, Source: WhoisSourceWHOISTCP, Detail: "checker: TCP WHOIS failed: " + err.Error()}
	}
	hasAvailable := thLineHasMarker(raw, thAvailableMarkers)
	hasTaken := thLineHasMarker(raw, thTakenMarkers)
	switch {
	case hasTaken && hasAvailable:
		return AvailabilityResult{Availability: models.AvailManualCheck, Source: WhoisSourceWHOISTCP, Detail: "TCP WHOIS response contains both registered and not-found markers; ambiguous"}
	case hasTaken:
		return AvailabilityResult{Availability: models.AvailTaken, Source: WhoisSourceWHOISTCP, Detail: "TCP WHOIS: registered markers found"}
	case hasAvailable:
		if verifiedDead {
			return AvailabilityResult{
				Availability: models.AvailAvailable,
				Source:       WhoisSourceWHOISTCP,
				Detail:       "TCP WHOIS not-found markers + verified DEAD_DOMAIN (retry 2 + LookupNS)",
			}
		}
		return AvailabilityResult{
			Availability: models.AvailManualCheck,
			Source:       WhoisSourceWHOISTCP,
			Detail:       "TCP WHOIS not-found markers without verified DEAD_DOMAIN evidence; refusing AVAILABLE",
		}
	default:
		return AvailabilityResult{Availability: models.AvailManualCheck, Source: WhoisSourceWHOISTCP, Detail: "TCP WHOIS response has no known markers; ambiguous"}
	}
}

func thLineHasMarker(raw string, markers []string) bool {
	compactMarkers := make([]string, 0, len(markers))
	for _, m := range markers {
		compactMarkers = append(compactMarkers, strings.Join(strings.Fields(strings.ToLower(m)), ""))
	}
	for _, line := range strings.Split(raw, "\n") {
		compact := strings.Join(strings.Fields(strings.ToLower(line)), "")
		if compact == "" {
			continue
		}
		for _, m := range compactMarkers {
			if strings.HasPrefix(compact, m) {
				return true
			}
		}
	}
	return false
}

// tldOf returns the last label of a root domain ("example.com" -> "com").
func tldOf(root string) string {
	if i := strings.LastIndex(root, "."); i >= 0 && i < len(root)-1 {
		return root[i+1:]
	}
	return root
}
