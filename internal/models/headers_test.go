package models

import (
	"net/http"
	"testing"
)

func TestApplyBrowserHeadersFullSet(t *testing.T) {
	h := make(http.Header)
	ApplyBrowserHeaders(h)
	want := map[string]string{
		"User-Agent":                UserAgent,
		"Accept":                    "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8",
		"Accept-Language":           "th-TH,th;q=0.9,en-US;q=0.8,en;q=0.7",
		"Sec-Fetch-Dest":            "document",
		"Sec-Fetch-Mode":            "navigate",
		"Sec-Fetch-Site":            "none",
		"Sec-Fetch-User":            "?1",
		"Upgrade-Insecure-Requests": "1",
		"Sec-Ch-Ua":                 `"Google Chrome";v="131", "Chromium";v="131", "Not_A Brand";v="24"`,
		"Sec-Ch-Ua-Mobile":          "?0",
		"Sec-Ch-Ua-Platform":        `"Windows"`,
	}
	for name, wantVal := range want {
		if got := h.Get(name); got != wantVal {
			t.Errorf("header %s = %q, want %q", name, got, wantVal)
		}
	}
}
