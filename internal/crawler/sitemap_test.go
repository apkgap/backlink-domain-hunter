package crawler

import (
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func urlsetXML(urls ...string) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?><urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">`)
	for _, u := range urls {
		fmt.Fprintf(&b, `<url><loc>%s</loc></url>`, u)
	}
	b.WriteString(`</urlset>`)
	return b.String()
}

func sitemapIndexXML(urls ...string) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?><sitemapindex xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">`)
	for _, u := range urls {
		fmt.Fprintf(&b, `<sitemap><loc>%s</loc></sitemap>`, u)
	}
	b.WriteString(`</sitemapindex>`)
	return b.String()
}

func gzipBytes(t *testing.T, s string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write([]byte(s)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

type sitemapFixture struct {
	mu   sync.Mutex
	hits map[string]int
	mux  *http.ServeMux
}

func newSitemapFixture() *sitemapFixture {
	return &sitemapFixture{hits: make(map[string]int), mux: http.NewServeMux()}
}

func (f *sitemapFixture) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.hits[r.URL.Path]++
	f.mu.Unlock()
	f.mux.ServeHTTP(w, r)
}

func (f *sitemapFixture) hit(path string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.hits[path]
}

func TestSitemapRobotsDiscovery(t *testing.T) {
	f := newSitemapFixture()
	srv := httptest.NewServer(f)
	defer srv.Close()
	f.mux.HandleFunc("/robots.txt", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "User-agent: *\nDisallow: /private\nSitemap: %s/sitemap-a.xml\nsitemap: %s/sitemap-b.xml\n", srv.URL, srv.URL)
	})
	f.mux.HandleFunc("/sitemap-a.xml", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, urlsetXML(srv.URL+"/p1", srv.URL+"/p2"))
	})
	f.mux.HandleFunc("/sitemap-b.xml", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, urlsetXML(srv.URL+"/p2", srv.URL+"/p3"))
	})
	d := NewSitemapDiscoverer(srv.Client())
	got, err := d.Discover(context.Background(), srv.URL+"/", 100)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{srv.URL + "/p1", srv.URL + "/p2", srv.URL + "/p3"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
	if f.hit("/robots.txt") != 1 {
		t.Fatalf("robots hits = %d, want 1", f.hit("/robots.txt"))
	}
}

func TestSitemapFallbackPaths(t *testing.T) {
	t.Run("sitemap.xml", func(t *testing.T) {
		f := newSitemapFixture()
		srv := httptest.NewServer(f)
		defer srv.Close()
		f.mux.HandleFunc("/sitemap.xml", func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, urlsetXML(srv.URL+"/only"))
		})
		d := NewSitemapDiscoverer(srv.Client())
		got, err := d.Discover(context.Background(), srv.URL+"/", 100)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 || got[0] != srv.URL+"/only" {
			t.Fatalf("got %v", got)
		}
		if f.hit("/robots.txt") != 1 || f.hit("/sitemap.xml") != 1 {
			t.Fatalf("hits robots=%d sitemap=%d", f.hit("/robots.txt"), f.hit("/sitemap.xml"))
		}
		if f.hit("/sitemap_index.xml") != 0 {
			t.Fatal("sitemap_index.xml must not be probed when sitemap.xml works")
		}
	})
	t.Run("sitemap_index.xml", func(t *testing.T) {
		f := newSitemapFixture()
		srv := httptest.NewServer(f)
		defer srv.Close()
		f.mux.HandleFunc("/sitemap_index.xml", func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, urlsetXML(srv.URL+"/idx"))
		})
		d := NewSitemapDiscoverer(srv.Client())
		got, err := d.Discover(context.Background(), srv.URL+"/", 100)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 || got[0] != srv.URL+"/idx" {
			t.Fatalf("got %v", got)
		}
		if f.hit("/sitemap.xml") != 1 || f.hit("/sitemap_index.xml") != 1 {
			t.Fatalf("hits sitemap=%d index=%d", f.hit("/sitemap.xml"), f.hit("/sitemap_index.xml"))
		}
	})
}

func TestSitemapNestedIndexWithGzip(t *testing.T) {
	f := newSitemapFixture()
	srv := httptest.NewServer(f)
	defer srv.Close()
	f.mux.HandleFunc("/robots.txt", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "Sitemap: %s/sitemap.xml\n", srv.URL)
	})
	f.mux.HandleFunc("/sitemap.xml", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, sitemapIndexXML(srv.URL+"/level2.xml.gz"))
	})
	f.mux.HandleFunc("/level2.xml.gz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/gzip")
		w.Write(gzipBytes(t, sitemapIndexXML(srv.URL+"/level3.xml")))
	})
	f.mux.HandleFunc("/level3.xml", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, urlsetXML(srv.URL+"/deep1", srv.URL+"/deep2"))
	})
	d := NewSitemapDiscoverer(srv.Client())
	got, err := d.Discover(context.Background(), srv.URL+"/", 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != srv.URL+"/deep1" || got[1] != srv.URL+"/deep2" {
		t.Fatalf("got %v", got)
	}
	if f.hit("/level2.xml.gz") != 1 || f.hit("/level3.xml") != 1 {
		t.Fatalf("hits level2=%d level3=%d", f.hit("/level2.xml.gz"), f.hit("/level3.xml"))
	}
}

func TestSitemapDepthLimit(t *testing.T) {
	f := newSitemapFixture()
	srv := httptest.NewServer(f)
	defer srv.Close()
	f.mux.HandleFunc("/robots.txt", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "Sitemap: %s/sitemap.xml\n", srv.URL)
	})
	f.mux.HandleFunc("/sitemap.xml", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, sitemapIndexXML(srv.URL+"/index2.xml"))
	})
	f.mux.HandleFunc("/index2.xml", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, sitemapIndexXML(srv.URL+"/index3.xml"))
	})
	f.mux.HandleFunc("/index3.xml", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, sitemapIndexXML(srv.URL+"/too-deep.xml"))
	})
	f.mux.HandleFunc("/too-deep.xml", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, urlsetXML(srv.URL+"/never"))
	})
	d := NewSitemapDiscoverer(srv.Client())
	got, err := d.Discover(context.Background(), srv.URL+"/", 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("got %v, want no URLs beyond depth 3", got)
	}
	if f.hit("/index3.xml") != 1 {
		t.Fatalf("index3 hits = %d, want 1", f.hit("/index3.xml"))
	}
	if f.hit("/too-deep.xml") != 0 {
		t.Fatal("fourth-level sitemap must not be fetched")
	}
}

func TestSitemapURLCap(t *testing.T) {
	f := newSitemapFixture()
	srv := httptest.NewServer(f)
	defer srv.Close()
	var urls []string
	for i := 0; i < 50; i++ {
		urls = append(urls, fmt.Sprintf("%s/p%d", srv.URL, i))
	}
	f.mux.HandleFunc("/robots.txt", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "Sitemap: %s/sitemap.xml\n", srv.URL)
	})
	f.mux.HandleFunc("/sitemap.xml", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, urlsetXML(urls...))
	})
	d := NewSitemapDiscoverer(srv.Client())
	got, err := d.Discover(context.Background(), srv.URL+"/", 9)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 9 {
		t.Fatalf("len = %d, want capped at 9", len(got))
	}
}

func TestSitemapCapAcrossIndexChildren(t *testing.T) {
	f := newSitemapFixture()
	srv := httptest.NewServer(f)
	defer srv.Close()
	f.mux.HandleFunc("/robots.txt", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "Sitemap: %s/sitemap.xml\n", srv.URL)
	})
	f.mux.HandleFunc("/sitemap.xml", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, sitemapIndexXML(srv.URL+"/a.xml", srv.URL+"/b.xml"))
	})
	f.mux.HandleFunc("/a.xml", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, urlsetXML(srv.URL+"/a1", srv.URL+"/a2", srv.URL+"/a3"))
	})
	f.mux.HandleFunc("/b.xml", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, urlsetXML(srv.URL+"/b1", srv.URL+"/b2", srv.URL+"/b3"))
	})
	d := NewSitemapDiscoverer(srv.Client())
	got, err := d.Discover(context.Background(), srv.URL+"/", 4)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 4 {
		t.Fatalf("len = %d, want capped at 4 across children", len(got))
	}
}

func TestSitemapGzipURLSetDirect(t *testing.T) {
	f := newSitemapFixture()
	srv := httptest.NewServer(f)
	defer srv.Close()
	f.mux.HandleFunc("/robots.txt", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "Sitemap: %s/sitemap.xml.gz\n", srv.URL)
	})
	f.mux.HandleFunc("/sitemap.xml.gz", func(w http.ResponseWriter, r *http.Request) {
		w.Write(gzipBytes(t, urlsetXML(srv.URL+"/gz1")))
	})
	d := NewSitemapDiscoverer(srv.Client())
	got, err := d.Discover(context.Background(), srv.URL+"/", 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != srv.URL+"/gz1" {
		t.Fatalf("got %v", got)
	}
}

func TestSitemapIndexLoopTerminates(t *testing.T) {
	f := newSitemapFixture()
	srv := httptest.NewServer(f)
	defer srv.Close()
	f.mux.HandleFunc("/robots.txt", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "Sitemap: %s/sitemap.xml\n", srv.URL)
	})
	f.mux.HandleFunc("/sitemap.xml", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, sitemapIndexXML(srv.URL+"/sitemap.xml", srv.URL+"/other.xml"))
	})
	f.mux.HandleFunc("/other.xml", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, urlsetXML(srv.URL+"/x"))
	})
	d := NewSitemapDiscoverer(srv.Client())
	got, err := d.Discover(context.Background(), srv.URL+"/", 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != srv.URL+"/x" {
		t.Fatalf("got %v", got)
	}
	if f.hit("/sitemap.xml") != 1 {
		t.Fatalf("self-referencing index fetched %d times", f.hit("/sitemap.xml"))
	}
}

func TestSitemapNothingFound(t *testing.T) {
	f := newSitemapFixture()
	srv := httptest.NewServer(f)
	defer srv.Close()
	d := NewSitemapDiscoverer(srv.Client())
	got, err := d.Discover(context.Background(), srv.URL+"/", 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("got %v, want empty", got)
	}
}

func TestSitemapCancelledContext(t *testing.T) {
	f := newSitemapFixture()
	srv := httptest.NewServer(f)
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	d := NewSitemapDiscoverer(srv.Client())
	if _, err := d.Discover(ctx, srv.URL+"/", 100); err == nil {
		t.Fatal("expected cancellation error")
	}
}

func TestSitemapInvalidSeed(t *testing.T) {
	d := NewSitemapDiscoverer(nil)
	if _, err := d.Discover(context.Background(), "ftp://example.com/", 10); err == nil {
		t.Fatal("expected scheme error")
	}
	if _, err := d.Discover(context.Background(), "http://", 10); err == nil {
		t.Fatal("expected missing-host error")
	}
}
