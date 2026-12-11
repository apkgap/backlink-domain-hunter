package checker

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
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

func TestStatusCheckerSendsFullBrowserHeaders(t *testing.T) {
	var mu sync.Mutex
	var headHeader, getHeader http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		if r.Method == http.MethodHead {
			headHeader = r.Header.Clone()
		} else {
			getHeader = r.Header.Clone()
		}
		mu.Unlock()
		if r.Method == http.MethodHead {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	c := NewStatusChecker(WithStatusHTTPClient(srv.Client()))
	res := c.Check(context.Background(), srv.URL+"/page")
	if res.Status != models.StatusActive {
		t.Fatalf("status = %q, want ACTIVE_200", res.Status)
	}
	mu.Lock()
	defer mu.Unlock()
	if headHeader == nil || getHeader == nil {
		t.Fatal("expected a HEAD request and a GET fallback request")
	}
	assertFullBrowserHeaders(t, headHeader)
	assertFullBrowserHeaders(t, getHeader)
}

func TestStatusCheckerDefaultTransportIsChrome(t *testing.T) {
	c := NewStatusChecker()
	if _, ok := c.client.Transport.(*httpx.ChromeTransport); !ok {
		t.Fatalf("default checker transport = %T, want *httpx.ChromeTransport", c.client.Transport)
	}
}

func TestStatusCheckerStandardTransportOption(t *testing.T) {
	c := NewStatusChecker(WithStatusStandardTransport())
	if c.client.Transport != nil {
		t.Fatalf("standard option left transport %T, want nil (net/http default)", c.client.Transport)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	res := c.Check(context.Background(), srv.URL)
	if res.Status != models.StatusActive {
		t.Fatalf("status = %q, want ACTIVE_200", res.Status)
	}
}

func TestStatusCheckerUserAgentOverrideKeepsBrowserSet(t *testing.T) {
	var got http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	c := NewStatusChecker(WithStatusHTTPClient(srv.Client()), WithUserAgent("custom-agent"))
	c.Check(context.Background(), srv.URL)
	if got == nil {
		t.Fatal("no request reached the server")
	}
	if got.Get("User-Agent") != "custom-agent" {
		t.Fatalf("User-Agent = %q, want the injected override", got.Get("User-Agent"))
	}
	if got.Get("Sec-Fetch-Mode") != "navigate" || got.Get("Sec-Ch-Ua-Mobile") != "?0" {
		t.Fatalf("browser header set lost on UA override: %v", got)
	}
}
