package models

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// TestEnumStrings locks every enum constant to the exact string frozen in
// docs/03-contracts-and-database-schema.md §1. Any drift here breaks the
// frontend mirror and the SQLite CHECK-less TEXT columns silently, so the
// expected values are written out literally, not derived from the constants.
func TestEnumStrings(t *testing.T) {
	t.Run("CrawlMode", func(t *testing.T) {
		cases := []struct {
			got  CrawlMode
			want string
		}{
			{CrawlModeFast, "FAST_HTTP"},
			{CrawlModeJS, "JS_RENDER"},
			{CrawlModeHybrid, "HYBRID"},
		}
		for _, c := range cases {
			if string(c.got) != c.want {
				t.Errorf("CrawlMode: got %q, want %q", c.got, c.want)
			}
		}
	})

	t.Run("JobStatus", func(t *testing.T) {
		cases := []struct {
			got  JobStatus
			want string
		}{
			{JobPending, "PENDING"},
			{JobRunning, "RUNNING"},
			{JobPaused, "PAUSED"},
			{JobCompleted, "COMPLETED"},
			{JobStopped, "STOPPED"},
			{JobFailed, "FAILED"},
		}
		for _, c := range cases {
			if string(c.got) != c.want {
				t.Errorf("JobStatus: got %q, want %q", c.got, c.want)
			}
		}
	})

	t.Run("LinkPlacement", func(t *testing.T) {
		cases := []struct {
			got  LinkPlacement
			want string
		}{
			{PlacementContent, "CONTENT"},
			{PlacementBoilerplate, "BOILERPLATE"},
			{PlacementUnknown, "UNKNOWN"},
		}
		for _, c := range cases {
			if string(c.got) != c.want {
				t.Errorf("LinkPlacement: got %q, want %q", c.got, c.want)
			}
		}
	})

	t.Run("LinkStatus", func(t *testing.T) {
		cases := []struct {
			got  LinkStatus
			want string
		}{
			{StatusPending, "PENDING"},
			{StatusActive, "ACTIVE_200"},
			{StatusRedirect, "REDIRECT"},
			{StatusBrokenPage, "BROKEN_404"},
			{StatusBlockedWAF, "BLOCKED_WAF"},
			{StatusServerErr, "SERVER_5XX"},
			{StatusTimeout, "TIMEOUT"},
			{StatusDeadDomain, "DEAD_DOMAIN"},
		}
		for _, c := range cases {
			if string(c.got) != c.want {
				t.Errorf("LinkStatus: got %q, want %q", c.got, c.want)
			}
		}
	})

	t.Run("DomainAvailability", func(t *testing.T) {
		cases := []struct {
			got  DomainAvailability
			want string
		}{
			{AvailUnchecked, "UNCHECKED"},
			{AvailTaken, "TAKEN"},
			{AvailAvailable, "AVAILABLE"},
			{AvailManualCheck, "MANUAL_CHECK"},
			{AvailError, "ERROR"},
		}
		for _, c := range cases {
			if string(c.got) != c.want {
				t.Errorf("DomainAvailability: got %q, want %q", c.got, c.want)
			}
		}
	})
}

// TestAmendmentJSONTags locks the JSON shape of the three Arena-approved
// amendments (docs/00 §6): LogPayload, RecheckUpdatedPayload (note: linkId,
// never id — B29) and LinkFilter.Preset.
func TestAmendmentJSONTags(t *testing.T) {
	t.Run("LogPayload", func(t *testing.T) {
		b, err := json.Marshal(LogPayload{Level: "INFO", Time: "2026-12-11T14:00:00Z", Message: "hello"})
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		var m map[string]any
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		wantKeys := []string{"level", "time", "message"}
		if len(m) != len(wantKeys) {
			t.Fatalf("LogPayload JSON keys = %v, want exactly %v", m, wantKeys)
		}
		for _, k := range wantKeys {
			if _, ok := m[k]; !ok {
				t.Errorf("LogPayload missing JSON key %q", k)
			}
		}
	})

	t.Run("RecheckUpdatedPayload", func(t *testing.T) {
		b, err := json.Marshal(RecheckUpdatedPayload{
			LinkID:             7,
			Status:             StatusActive,
			DomainAvailability: AvailTaken,
			HttpCode:           200,
			WaybackFirstSeen:   "2018-04-12",
		})
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		var m map[string]any
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		wantKeys := []string{"linkId", "status", "domainAvailability", "httpCode", "waybackFirstSeen"}
		if len(m) != len(wantKeys) {
			t.Fatalf("RecheckUpdatedPayload JSON keys = %v, want exactly %v", m, wantKeys)
		}
		for _, k := range wantKeys {
			if _, ok := m[k]; !ok {
				t.Errorf("RecheckUpdatedPayload missing JSON key %q", k)
			}
		}
		if _, ok := m["id"]; ok {
			t.Error("RecheckUpdatedPayload must use linkId, not id (B29)")
		}
		if m["linkId"] != float64(7) {
			t.Errorf("linkId = %v, want 7", m["linkId"])
		}
	})

	t.Run("LinkFilter.Preset", func(t *testing.T) {
		f := LinkFilter{Preset: "NEEDS_ATTENTION"}
		b, err := json.Marshal(f)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		if !strings.Contains(string(b), `"preset":"NEEDS_ATTENTION"`) {
			t.Errorf("LinkFilter JSON missing preset tag: %s", b)
		}
		var back LinkFilter
		if err := json.Unmarshal(b, &back); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if back.Preset != "NEEDS_ATTENTION" {
			t.Errorf("Preset round-trip = %q, want NEEDS_ATTENTION", back.Preset)
		}
	})
}

// TestJSONTagsCamelCase guards the convention that every JSON tag in the
// frozen contract is lowerCamelCase (docs/AGENTS.md conventions). It walks all
// exported struct fields via reflection so a future field addition with a
// snake_case or missing tag fails here.
func TestJSONTagsCamelCase(t *testing.T) {
	types := []reflect.Type{
		reflect.TypeOf(ScanConfig{}),
		reflect.TypeOf(ScanJob{}),
		reflect.TypeOf(OutboundLink{}),
		reflect.TypeOf(LinkFilter{}),
		reflect.TypeOf(PaginatedLinks{}),
		reflect.TypeOf(ProgressPayload{}),
		reflect.TypeOf(LogPayload{}),
		reflect.TypeOf(RecheckUpdatedPayload{}),
	}
	for _, typ := range types {
		for i := 0; i < typ.NumField(); i++ {
			f := typ.Field(i)
			tag := f.Tag.Get("json")
			if tag == "" || tag == "-" {
				t.Errorf("%s.%s: missing json tag", typ.Name(), f.Name)
				continue
			}
			name := strings.Split(tag, ",")[0]
			if name == "" {
				t.Errorf("%s.%s: empty json name", typ.Name(), f.Name)
				continue
			}
			if strings.ContainsAny(name, "_- ") || strings.ToLower(name[:1]) != name[:1] {
				t.Errorf("%s.%s: json tag %q is not lowerCamelCase", typ.Name(), f.Name, name)
			}
		}
	}
}
