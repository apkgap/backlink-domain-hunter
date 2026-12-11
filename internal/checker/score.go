package checker

import (
	"fmt"
	"strings"
	"time"

	"backlink-domain-hunter/internal/models"
)

var scoreSpamWords = []string{
	"casino", "slot", "พนัน", "บาคาร่า", "loan", "เงินกู้",
	"pharmacy", "viagra", "replica", "escort",
}

var scoreKnownFlags = []string{"parked", "soft404", "hijack"}

type ScoreSignals struct {
	WaybackFirstSeen string
	WaybackMonths    int
	InJobInbound     int
	AnchorText       string
	ContextText      string
	Flags            string
	Availability     models.DomainAvailability
}

func ScoreDomain(sig ScoreSignals, now time.Time) (int, string) {
	score := 50
	reasons := make([]string, 0, 6)

	ageYears := -1
	if sig.WaybackFirstSeen != "" {
		if t, err := time.Parse("2006-01-02", sig.WaybackFirstSeen); err == nil {
			ageYears = scoreFullYears(t, now)
		}
	}
	switch {
	case ageYears >= 10:
		score += 20
		reasons = append(reasons, fmt.Sprintf("age=%dy", ageYears))
	case ageYears >= 5:
		score += 15
		reasons = append(reasons, fmt.Sprintf("age=%dy", ageYears))
	case ageYears >= 0:
		reasons = append(reasons, fmt.Sprintf("age=%dy", ageYears))
	default:
		reasons = append(reasons, "age=none")
	}

	switch {
	case sig.WaybackMonths >= 60:
		score += 15
	case sig.WaybackMonths >= 24:
		score += 10
	}
	reasons = append(reasons, fmt.Sprintf("months=%d", sig.WaybackMonths))

	switch {
	case sig.InJobInbound >= 20:
		score += 15
	case sig.InJobInbound >= 5:
		score += 10
	}
	reasons = append(reasons, fmt.Sprintf("injob=%d", sig.InJobInbound))

	if word := scoreSpamHit(sig.AnchorText, sig.ContextText); word != "" {
		score -= 20
		reasons = append(reasons, "anchor=spam:"+word)
	} else {
		reasons = append(reasons, "anchor=clean")
	}

	flags := scoreFlagList(sig.Flags)
	if len(flags) > 0 {
		penalty := 25 * len(flags)
		if penalty > 50 {
			penalty = 50
		}
		score -= penalty
		reasons = append(reasons, "flags="+strings.Join(flags, ","))
	} else {
		reasons = append(reasons, "flags=none")
	}

	avail := sig.Availability
	if avail == "" {
		avail = models.AvailUnchecked
	}
	switch avail {
	case models.AvailAvailable:
		score += 10
	case models.AvailManualCheck:
		score -= 5
	}
	reasons = append(reasons, "avail="+string(avail))

	if score < 0 {
		score = 0
	}
	if score > 100 {
		score = 100
	}
	return score, strings.Join(reasons, ";")
}

func scoreFullYears(from, to time.Time) int {
	years := to.Year() - from.Year()
	if to.Month() < from.Month() || (to.Month() == from.Month() && to.Day() < from.Day()) {
		years--
	}
	return years
}

func scoreSpamHit(anchor, context string) string {
	haystack := strings.ToLower(anchor + " " + context)
	for _, word := range scoreSpamWords {
		if strings.Contains(haystack, word) {
			return word
		}
	}
	return ""
}

func scoreFlagList(flags string) []string {
	var out []string
	for _, part := range strings.Split(flags, ",") {
		part = strings.TrimSpace(part)
		for _, known := range scoreKnownFlags {
			if part == known {
				out = append(out, known)
				break
			}
		}
	}
	return out
}
