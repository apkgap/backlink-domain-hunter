package crawler

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"backlink-domain-hunter/internal/models"
)

func TestFastFetcherRenderHeadersAndBody(t *testing.T) {
	var gotUA, gotAccept string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUA = r.Header.Get("User-Agent")
		gotAccept = r.Header.Get("Accept")
		fmt.Fprint(w, "<html><body>hello</body></html>")
	}))
	defer srv.Close()
	f := NewFastFetcher(WithFetcherHTTPClient(srv.Client()))
	res, err := f.Render(context.Background(), srv.URL+"/page", models.ScanConfig{})
	if err != nil {
		t.Fatal(err)
	}
	if res.HTML != "<html><body>hello</body></html>" {
		t.Fatalf("html = %q", res.HTML)
	}
	if res.FinalURL != srv.URL+"/page" {
		t.Fatalf("finalURL = %q, want %q", res.FinalURL, srv.URL+"/page")
	}
	if !strings.Contains(gotUA, "Mozilla/5.0") || !strings.Contains(gotUA, "Chrome/") {
		t.Fatalf("UA not realistic: %q", gotUA)
	}
	if !strings.Contains(gotAccept, "text/html") {
		t.Fatalf("Accept = %q", gotAccept)
	}
}

func TestFastFetcherNon2xxIsError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "gone", http.StatusNotFound)
	}))
	defer srv.Close()
	f := NewFastFetcher(WithFetcherHTTPClient(srv.Client()))
	if _, err := f.Render(context.Background(), srv.URL+"/missing", models.ScanConfig{}); err == nil {
		t.Fatal("expected error for 404")
	} else if !strings.Contains(err.Error(), "404") {
		t.Fatalf("error should mention status: %v", err)
	}
}

func TestFastFetcherBodyCap(t *testing.T) {
	big := strings.Repeat("a", 5000)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, big)
	}))
	defer srv.Close()
	f := NewFastFetcher(WithFetcherHTTPClient(srv.Client()), WithFetchBodyLimit(1024))
	res, err := f.Render(context.Background(), srv.URL+"/big", models.ScanConfig{})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.HTML) != 1024 {
		t.Fatalf("len = %d, want capped at 1024", len(res.HTML))
	}
}

func TestFastFetcherTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
		fmt.Fprint(w, "late")
	}))
	defer srv.Close()
	f := NewFastFetcher(WithFetcherHTTPClient(srv.Client()), WithFetchTimeout(30*time.Millisecond))
	if _, err := f.Render(context.Background(), srv.URL+"/slow", models.ScanConfig{}); err == nil {
		t.Fatal("expected timeout error")
	}
}

func TestFastFetcherCancelledContext(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "ok")
	}))
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	f := NewFastFetcher(WithFetcherHTTPClient(srv.Client()))
	if _, err := f.Render(ctx, srv.URL+"/x", models.ScanConfig{}); err == nil {
		t.Fatal("expected cancellation error")
	}
}

func TestFastFetcherSatisfiesPageRenderer(t *testing.T) {
	var r PageRenderer = NewFastFetcher()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "<html></html>")
	}))
	defer srv.Close()
	if _, err := r.Render(context.Background(), srv.URL+"/", models.ScanConfig{}); err != nil {
		t.Fatal(err)
	}
}
