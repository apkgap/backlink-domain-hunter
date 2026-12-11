package checker

// rdap_bootstrap_test.go — proves the allowlist is a static IANA snapshot
// (B15): no runtime fetch, real TLDs present, .th second-level zones absent.

import (
	"sort"
	"testing"
)

func TestRDAPBootstrapSnapshot(t *testing.T) {
	// Common RDAP TLDs from the real IANA bootstrap must be present.
	for _, tld := range []string{"com", "net", "org", "info", "biz", "dev", "app", "ai"} {
		if !IsRDAPAllowed(tld) {
			t.Errorf("IsRDAPAllowed(%q) = false, want true (IANA snapshot)", tld)
		}
	}
	// Snapshot fidelity: the docs/04 example list mentions io/co/me, but the
	// real IANA bootstrap (publication 2026-12-02) does NOT publish RDAP for
	// them. The embedded snapshot — not the docs example — is the allowlist,
	// so an RDAP 404 for these TLDs must never yield AVAILABLE.
	for _, tld := range []string{"io", "co", "me"} {
		if IsRDAPAllowed(tld) {
			t.Errorf("IsRDAPAllowed(%q) = true, but the IANA snapshot has no RDAP service for it", tld)
		}
	}
	// Case-insensitive and leading-dot tolerant.
	if !IsRDAPAllowed("COM") || !IsRDAPAllowed(".com") {
		t.Error("IsRDAPAllowed must normalize case and leading dot")
	}
	// .th second-level zones are NOT distinct TLDs in the bootstrap.
	for _, tld := range []string{"co.th", "in.th", "or.th", "ac.th"} {
		if IsRDAPAllowed(tld) {
			t.Errorf("IsRDAPAllowed(%q) = true; these are not bootstrap TLDs", tld)
		}
	}
	// A garbage TLD must never be allowlisted.
	if IsRDAPAllowed("m3notarealtld") {
		t.Error("garbage TLD allowlisted")
	}
	// Snapshot fidelity: IANA currently publishes an RDAP service for "th".
	// The snapshot keeps it, but whois.go's family override (tested in
	// whois_test.go) guarantees .th never reaches RDAP anyway (B15).
	if !IsRDAPAllowed("th") {
		t.Error("snapshot should faithfully contain the IANA 'th' entry")
	}
	// The snapshot is substantial (the docs/04 example list is NOT the list).
	all := RDAPAllowedTLDs()
	if len(all) < 1000 {
		t.Fatalf("allowlist has %d TLDs; expected the full IANA snapshot (>1000)", len(all))
	}
	if !sort.StringsAreSorted(all) {
		t.Fatal("RDAPAllowedTLDs must return a sorted copy")
	}
	if RDAPBootstrapPublication == "" {
		t.Fatal("snapshot publication timestamp missing")
	}
}
