package models

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// TestContractMirror is the objective cross-language contract gate required by
// docs/00-build-plan.md B8 and §3 row M7: the hand-maintained TypeScript mirror
// (frontend/src/lib/types.ts) must not drift from the frozen Go contract
// (internal/models/types.go, docs/03-contracts-and-database-schema.md §1).
//
// It asserts BIDIRECTIONALLY:
//   - every Go json tag appears as an identically named camelCase TS property,
//     AND every TS property of the eight frozen interfaces maps back to a Go
//     json tag (no extra TS fields);
//   - each TS property's primitive type matches the Go field type;
//   - every Go enum value appears in the matching TS union, AND every TS union
//     literal maps back to a Go enum value (the sets are equal);
//   - the three Arena amendments (LogPayload, RecheckUpdatedPayload,
//     LinkFilter.preset — B23) exist on both sides;
//   - recheck:updated keeps linkId on both sides, never id (B29).
//
// The mutation_teeth subtest proves the gate has teeth by mutating a temp copy
// of the mirror and asserting each drift is caught. Deterministic and offline.
func TestContractMirror(t *testing.T) {
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller cannot resolve this test's source path")
	}
	dir := filepath.Dir(thisFile)
	goPath := filepath.Join(dir, "types.go")
	tsPath := filepath.Join(dir, "..", "..", "frontend", "src", "lib", "types.ts")

	tsRaw, err := os.ReadFile(tsPath)
	if err != nil {
		t.Fatalf("TypeScript contract mirror missing or unreadable: %v\nexpected it at %s (resolved from %s)\nThe frozen contract (docs/03 §1, docs/00 B8) requires frontend/src/lib/types.ts — restore the mirror; this gate must not be skipped.", err, tsPath, thisFile)
	}
	goRaw, err := os.ReadFile(goPath)
	if err != nil {
		t.Fatalf("cannot read frozen Go contract %s: %v", goPath, err)
	}

	ts := mirrorStripComments(string(tsRaw))

	structs := []reflect.Type{
		reflect.TypeFor[ScanConfig](),
		reflect.TypeFor[ScanJob](),
		reflect.TypeFor[OutboundLink](),
		reflect.TypeFor[LinkFilter](),
		reflect.TypeFor[PaginatedLinks](),
		reflect.TypeFor[ProgressPayload](),
		reflect.TypeFor[LogPayload](),
		reflect.TypeFor[RecheckUpdatedPayload](),
	}
	enums := []mirrorEnum{
		{"CrawlMode", []string{string(CrawlModeFast), string(CrawlModeJS), string(CrawlModeHybrid)}},
		{"JobStatus", []string{string(JobPending), string(JobRunning), string(JobPaused), string(JobCompleted), string(JobStopped), string(JobFailed)}},
		{"LinkPlacement", []string{string(PlacementContent), string(PlacementBoilerplate), string(PlacementUnknown)}},
		{"LinkStatus", []string{string(StatusPending), string(StatusActive), string(StatusRedirect), string(StatusBrokenPage), string(StatusBlockedWAF), string(StatusServerErr), string(StatusTimeout), string(StatusDeadDomain)}},
		{"DomainAvailability", []string{string(AvailUnchecked), string(AvailTaken), string(AvailAvailable), string(AvailManualCheck), string(AvailError)}},
	}

	coveredStructs := make(map[string]bool, len(structs))
	for _, typ := range structs {
		coveredStructs[typ.Name()] = true
	}
	coveredEnums := make(map[string]bool, len(enums))
	for _, e := range enums {
		coveredEnums[e.name] = true
	}
	goSrc := string(goRaw)
	declaredStructs := make(map[string]bool)
	for _, m := range mirrorGoStructRe.FindAllStringSubmatch(goSrc, -1) {
		declaredStructs[m[1]] = true
		if !coveredStructs[m[1]] {
			t.Errorf("types.go declares struct %s but TestContractMirror does not cover it; add it to the struct list and mirror it in types.ts", m[1])
		}
	}
	for _, m := range mirrorGoStringTypeRe.FindAllStringSubmatch(goSrc, -1) {
		if !coveredEnums[m[1]] {
			t.Errorf("types.go declares string enum %s but TestContractMirror does not cover it; add its constants to the enum list and mirror the union in types.ts", m[1])
		}
	}

	for _, d := range mirrorDrift(structs, enums, ts) {
		t.Errorf("contract mirror drift: %s", d)
	}

	ifaces := mirrorInterfaces(ts)

	t.Run("amendments", func(t *testing.T) {
		for _, name := range []string{"LogPayload", "RecheckUpdatedPayload"} {
			if !declaredStructs[name] {
				t.Errorf("amendment %s missing from the Go contract types.go (docs/00 B23)", name)
			}
			if _, ok := ifaces[name]; !ok {
				t.Errorf("amendment %s missing from the TS mirror types.ts (docs/00 B23)", name)
			}
		}
		if !slices.Contains(mirrorJSONTags(reflect.TypeFor[LinkFilter]()), "preset") {
			t.Error(`amendment LinkFilter.Preset: Go LinkFilter has no json tag "preset" (docs/00 B23)`)
		}
		if props, ok := ifaces["LinkFilter"]; !ok || !props["preset"] {
			t.Error("amendment LinkFilter.preset: TS interface LinkFilter has no preset property (docs/00 B23)")
		}
		for _, tag := range []string{"contextText", "flags", "score", "scoreReasons"} {
			if !slices.Contains(mirrorJSONTags(reflect.TypeFor[OutboundLink]()), tag) {
				t.Errorf("amendment H/I/J: Go OutboundLink has no json tag %q (docs/00 §6)", tag)
			}
			if props, ok := ifaces["OutboundLink"]; !ok || !props[tag] {
				t.Errorf("amendment H/I/J: TS interface OutboundLink has no %s property (docs/00 §6)", tag)
			}
		}
	})

	t.Run("recheck_updated_keeps_linkId_B29", func(t *testing.T) {
		goTags := mirrorJSONTags(reflect.TypeFor[RecheckUpdatedPayload]())
		if !slices.Contains(goTags, "linkId") {
			t.Error("Go RecheckUpdatedPayload must keep json tag linkId (B29)")
		}
		if slices.Contains(goTags, "id") {
			t.Error("Go RecheckUpdatedPayload must not rename linkId to id (B29)")
		}
		props := ifaces["RecheckUpdatedPayload"]
		if !props["linkId"] {
			t.Error("TS RecheckUpdatedPayload must keep property linkId (B29)")
		}
		if props["id"] {
			t.Error("TS RecheckUpdatedPayload must not rename linkId to id (B29)")
		}
	})

	t.Run("mutation_teeth", func(t *testing.T) {
		mutations := []struct {
			name        string
			old         string
			new         string
			wantInDrift string
		}{
			{"missing_go_tag_in_ts", "waybackSnapshots: number;", "", "waybackSnapshots"},
			{"extra_ts_property", "export interface LogPayload {", "export interface LogPayload {\n  bogusExtra: string;", "bogusExtra"},
			{"wrong_primitive_type", "waybackSnapshots: number;", "waybackSnapshots: string;", "waybackSnapshots"},
			{"extra_union_literal", `| "ERROR";`, "| \"ERROR\"\n  | \"BOGUS_EXTRA\";", "BOGUS_EXTRA"},
			{"missing_union_literal", `| "TIMEOUT"`, "", "TIMEOUT"},
		}
		for _, mut := range mutations {
			t.Run(mut.name, func(t *testing.T) {
				mutated := strings.Replace(ts, mut.old, mut.new, 1)
				if mutated == ts {
					t.Fatalf("mutation pattern %q not found in the mirror; the teeth proof is stale", mut.old)
				}
				path := filepath.Join(t.TempDir(), "types_mutated.ts")
				if err := os.WriteFile(path, []byte(mutated), 0o600); err != nil {
					t.Fatalf("write temp copy: %v", err)
				}
				readBack, err := os.ReadFile(path)
				if err != nil {
					t.Fatalf("read temp copy: %v", err)
				}
				drift := mirrorDrift(structs, enums, mirrorStripComments(string(readBack)))
				if len(drift) == 0 {
					t.Fatalf("mutation %q produced no drift; the mirror gate has no teeth", mut.name)
				}
				found := false
				for _, d := range drift {
					if strings.Contains(d, mut.wantInDrift) {
						found = true
					}
				}
				if !found {
					t.Fatalf("mutation %q drift %v does not mention %q", mut.name, drift, mut.wantInDrift)
				}
			})
		}
		if drift := mirrorDrift(structs, enums, ts); len(drift) != 0 {
			t.Fatalf("the unmutated mirror reports drift: %v", drift)
		}
	})

	verdict := "contract mirror OK"
	if t.Failed() {
		verdict = "contract mirror DRIFT DETECTED"
	}
	t.Logf("%s: %d structs / %d enums checked bidirectionally (names + types + union sets) against %s", verdict, len(structs), len(enums), tsPath)
}

type mirrorEnum struct {
	name   string
	values []string
}

func mirrorDrift(structs []reflect.Type, enums []mirrorEnum, ts string) []string {
	ifaces := mirrorInterfaces(ts)
	ifaceTypes := mirrorInterfaceTypes(ts)
	unions := mirrorUnions(ts)
	var drift []string
	for _, typ := range structs {
		name := typ.Name()
		props, ok := ifaces[name]
		if !ok {
			drift = append(drift, fmt.Sprintf("TS mirror has no interface %s", name))
			continue
		}
		goFields := mirrorGoFields(typ)
		for tag, wantType := range goFields {
			if !props[tag] {
				drift = append(drift, fmt.Sprintf("%s: Go json tag %q has no matching TS property", name, tag))
				continue
			}
			if gotType := ifaceTypes[name][tag]; gotType != wantType {
				drift = append(drift, fmt.Sprintf("%s.%s: TS type %q, want %q", name, tag, gotType, wantType))
			}
		}
		for prop := range props {
			if _, ok := goFields[prop]; !ok {
				drift = append(drift, fmt.Sprintf("%s: TS property %q has no matching Go json tag", name, prop))
			}
		}
	}
	for _, e := range enums {
		lits, ok := unions[e.name]
		if !ok {
			drift = append(drift, fmt.Sprintf("TS mirror has no union type %s", e.name))
			continue
		}
		goSet := make(map[string]bool, len(e.values))
		for _, v := range e.values {
			goSet[v] = true
			if !lits[v] {
				drift = append(drift, fmt.Sprintf("%s: Go enum value %q missing from TS union", e.name, v))
			}
		}
		for lit := range lits {
			if !goSet[lit] {
				drift = append(drift, fmt.Sprintf("%s: TS union literal %q has no matching Go enum value", e.name, lit))
			}
		}
	}
	return drift
}

func mirrorGoFields(typ reflect.Type) map[string]string {
	out := make(map[string]string)
	for f := range typ.Fields() {
		tag := f.Tag.Get("json")
		if tag == "" || tag == "-" {
			continue
		}
		name, _, _ := strings.Cut(tag, ",")
		if name != "" {
			out[name] = mirrorTSType(f.Type)
		}
	}
	return out
}

func mirrorTSType(t reflect.Type) string {
	switch t.Kind() {
	case reflect.String:
		if t.Name() != "string" && t.PkgPath() != "" {
			return t.Name()
		}
		return "string"
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		return "number"
	case reflect.Bool:
		return "boolean"
	case reflect.Slice:
		return mirrorTSType(t.Elem()) + "[]"
	case reflect.Struct:
		return t.Name()
	default:
		return "?"
	}
}

var (
	mirrorBlockCommentRe = regexp.MustCompile(`(?s)/\*.*?\*/`)
	mirrorLineCommentRe  = regexp.MustCompile(`//[^\n]*`)
	mirrorInterfaceRe    = regexp.MustCompile(`(?m)^[ \t]*export[ \t]+interface[ \t]+([A-Za-z_][A-Za-z0-9_]*)[ \t]*\{`)
	mirrorPropRe         = regexp.MustCompile(`(?m)^[ \t]*(?:readonly[ \t]+)?([A-Za-z_$][A-Za-z0-9_$]*)[ \t]*\??[ \t]*:`)
	mirrorPropTypeRe     = regexp.MustCompile(`(?m)^[ \t]*(?:readonly[ \t]+)?([A-Za-z_$][A-Za-z0-9_$]*)[ \t]*\??[ \t]*:[ \t]*(.+?)[ \t]*;?[ \t]*$`)
	mirrorUnionRe        = regexp.MustCompile(`(?s)export[ \t]+type[ \t]+([A-Za-z_][A-Za-z0-9_]*)[ \t]*=(.*?);`)
	mirrorStringLitRe    = regexp.MustCompile(`"([^"\n]*)"`)
	mirrorGoStructRe     = regexp.MustCompile(`(?m)^type[ \t]+([A-Za-z_][A-Za-z0-9_]*)[ \t]+struct[ \t]*\{`)
	mirrorGoStringTypeRe = regexp.MustCompile(`(?m)^type[ \t]+([A-Za-z_][A-Za-z0-9_]*)[ \t]+string\b`)
)

func mirrorStripComments(ts string) string {
	ts = mirrorBlockCommentRe.ReplaceAllString(ts, "")
	return mirrorLineCommentRe.ReplaceAllString(ts, "")
}

func mirrorInterfaceBodies(ts string) map[string]string {
	out := make(map[string]string)
	for _, loc := range mirrorInterfaceRe.FindAllStringSubmatchIndex(ts, -1) {
		name := ts[loc[2]:loc[3]]
		depth, end := 1, loc[1]
		for end < len(ts) && depth > 0 {
			switch ts[end] {
			case '{':
				depth++
			case '}':
				depth--
			}
			end++
		}
		out[name] = ts[loc[1] : end-1]
	}
	return out
}

func mirrorInterfaces(ts string) map[string]map[string]bool {
	out := make(map[string]map[string]bool)
	for name, body := range mirrorInterfaceBodies(ts) {
		props := make(map[string]bool)
		for _, m := range mirrorPropRe.FindAllStringSubmatch(body, -1) {
			props[m[1]] = true
		}
		out[name] = props
	}
	return out
}

func mirrorInterfaceTypes(ts string) map[string]map[string]string {
	out := make(map[string]map[string]string)
	for name, body := range mirrorInterfaceBodies(ts) {
		types := make(map[string]string)
		for _, m := range mirrorPropTypeRe.FindAllStringSubmatch(body, -1) {
			types[m[1]] = strings.TrimSpace(m[2])
		}
		out[name] = types
	}
	return out
}

func mirrorUnions(ts string) map[string]map[string]bool {
	out := make(map[string]map[string]bool)
	for _, m := range mirrorUnionRe.FindAllStringSubmatch(ts, -1) {
		lits := make(map[string]bool)
		for _, lm := range mirrorStringLitRe.FindAllStringSubmatch(m[2], -1) {
			lits[lm[1]] = true
		}
		out[m[1]] = lits
	}
	return out
}

func mirrorJSONTags(typ reflect.Type) []string {
	var tags []string
	for f := range typ.Fields() {
		tag := f.Tag.Get("json")
		if tag == "" || tag == "-" {
			continue
		}
		name, _, _ := strings.Cut(tag, ",")
		if name != "" {
			tags = append(tags, name)
		}
	}
	return tags
}
