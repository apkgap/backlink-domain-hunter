package crawler

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

func TestSitemapFetchSendsFullBrowserHeaders(t *testing.T) {
	var mu sync.Mutex
	headersByPath := make(map[string]http.Header)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		headersByPath[r.URL.Path] = r.Header.Clone()
		mu.Unlock()
		switch r.URL.Path {
		case "/robots.txt":
			fmt.Fprintf(w, "Sitemap: http://%s/sitemap.xml\n", r.Host)
		case "/sitemap.xml":
			fmt.Fprint(w, urlsetXML("http://"+r.Host+"/p1"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	d := NewSitemapDiscoverer(srv.Client())
	urls, err := d.Discover(context.Background(), srv.URL+"/", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(urls) != 1 || urls[0] != srv.URL+"/p1" {
		t.Fatalf("urls = %v, want [%s/p1]", urls, srv.URL)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, path := range []string{"/robots.txt", "/sitemap.xml"} {
		h, ok := headersByPath[path]
		if !ok {
			t.Fatalf("no discovery request to %s", path)
		}
		assertFullBrowserHeaders(t, h)
	}
}
