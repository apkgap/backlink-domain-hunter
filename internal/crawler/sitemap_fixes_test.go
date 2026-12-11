package crawler

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSitemapDocumentCap(t *testing.T) {
	mux := http.NewServeMux()
	var children []string
	for i := 0; i < 150; i++ {
		children = append(children, fmt.Sprintf("/child%d.xml", i))
	}
	mux.HandleFunc("/sitemap.xml", func(w http.ResponseWriter, r *http.Request) {
		var urls []string
		for _, c := range children {
			urls = append(urls, "http://"+r.Host+c)
		}
		fmt.Fprint(w, sitemapIndexXML(urls...))
	})
	for i := 0; i < 150; i++ {
		path := fmt.Sprintf("/child%d.xml", i)
		page := fmt.Sprintf("/p%d", i)
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, urlsetXML("http://"+r.Host+page))
		})
	}
	srv := httptest.NewServer(mux)
	defer srv.Close()
	d := NewSitemapDiscoverer(srv.Client())
	pages, err := d.Discover(context.Background(), srv.URL+"/seed", 300)
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) > maxSitemapDocs {
		t.Fatalf("discovery returned %d pages, want bounded by the %d-document cap", len(pages), maxSitemapDocs)
	}
	if len(pages) >= 150 {
		t.Fatalf("document cap did not bound discovery: %d pages", len(pages))
	}
}
