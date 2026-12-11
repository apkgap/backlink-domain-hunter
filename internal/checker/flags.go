package checker

import (
	"net/url"
	"regexp"
	"strings"
)

var parkingMarkers = []string{
	"domain is for sale",
	"buy this domain",
	"parked free",
	"this domain is parked",
	"domain parking",
	"sedo",
	"afternic",
	"parkingcrew",
	"bodis",
}

var soft404TitleMarkers = []string{
	"404",
	"not found",
	"page not found",
	"does not exist",
	"no longer available",
}

var soft404BodyMarkers = []string{
	"404",
	"not found",
	"page not found",
	"error",
}

var titleRe = regexp.MustCompile(`(?s)<title[^>]*>(.*?)</title>`)

const soft404SmallBodyLimit = 1024

func containsAnyMarker(s string, markers []string) bool {
	for _, m := range markers {
		if strings.Contains(s, m) {
			return true
		}
	}
	return false
}

func extractTitle(lowerBody string) string {
	m := titleRe.FindStringSubmatch(lowerBody)
	if len(m) < 2 {
		return ""
	}
	return strings.TrimSpace(m[1])
}

func isSoft404(body, lowerBody string) bool {
	title := extractTitle(lowerBody)
	if title != "" && containsAnyMarker(title, soft404TitleMarkers) {
		return true
	}
	if len(body) < soft404SmallBodyLimit && containsAnyMarker(lowerBody, soft404BodyMarkers) {
		return true
	}
	return false
}

func isHijack(finalURL, targetURL string, parked bool) bool {
	if finalURL == "" || finalURL == targetURL {
		return false
	}
	fu, err := url.Parse(finalURL)
	if err != nil {
		return false
	}
	tu, err := url.Parse(targetURL)
	if err != nil {
		return false
	}
	if rootDomainOf(fu.Hostname()) == rootDomainOf(tu.Hostname()) {
		return false
	}
	homepage := strings.Trim(fu.Path, "/") == ""
	return homepage || parked
}

func DetectFlags(httpCode int, body, finalURL, targetURL string) string {
	if httpCode < 200 || httpCode > 299 {
		return ""
	}
	lowerBody := strings.ToLower(body)
	parked := containsAnyMarker(lowerBody, parkingMarkers)
	var flags []string
	if parked {
		flags = append(flags, "parked")
	}
	if isSoft404(body, lowerBody) {
		flags = append(flags, "soft404")
	}
	if isHijack(finalURL, targetURL, parked) {
		flags = append(flags, "hijack")
	}
	return strings.Join(flags, ",")
}
