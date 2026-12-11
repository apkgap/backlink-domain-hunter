package crawler

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"backlink-domain-hunter/internal/httpx"
	"backlink-domain-hunter/internal/models"
)

func assertFullBrowserHeaders(t *testing.T, h http.Header) {
	t.Helper()
	want := map[string]string{
		"User-Agent":                models.UserAgent,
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

func TestFastFetcherSendsFullBrowserHeaders(t *testing.T) {
	var got http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
		fmt.Fprint(w, "<html><body>ok</body></html>")
	}))
	defer srv.Close()
	f := NewFastFetcher(WithFetcherHTTPClient(srv.Client()))
	if _, err := f.Render(context.Background(), srv.URL+"/page", models.ScanConfig{}); err != nil {
		t.Fatal(err)
	}
	if got == nil {
		t.Fatal("no request reached the server")
	}
	assertFullBrowserHeaders(t, got)
}

func TestFastFetcherDefaultTransportIsChrome(t *testing.T) {
	f := NewFastFetcher()
	if _, ok := f.client.Transport.(*httpx.ChromeTransport); !ok {
		t.Fatalf("default fetcher transport = %T, want *httpx.ChromeTransport", f.client.Transport)
	}
}

func TestFastFetcherStandardTransportOption(t *testing.T) {
	f := NewFastFetcher(WithFetcherStandardTransport())
	if f.client.Transport != nil {
		t.Fatalf("standard option left transport %T, want nil (net/http default)", f.client.Transport)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "<html><body>ok</body></html>")
	}))
	defer srv.Close()
	if _, err := f.Render(context.Background(), srv.URL, models.ScanConfig{}); err != nil {
		t.Fatal(err)
	}
}

func TestEngineDefaultHTTPClientIsChrome(t *testing.T) {
	store := newEngineStore(t)
	e := NewEngine(store, nil)
	if _, ok := e.httpClient.Transport.(*httpx.ChromeTransport); !ok {
		t.Fatalf("default engine transport = %T, want *httpx.ChromeTransport", e.httpClient.Transport)
	}
	if _, ok := e.fast.client.Transport.(*httpx.ChromeTransport); !ok {
		t.Fatalf("engine fast fetcher transport = %T, want *httpx.ChromeTransport", e.fast.client.Transport)
	}
}
