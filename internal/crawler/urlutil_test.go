package crawler

import (
	"strings"
	"testing"
)

// TestExtractRootDomain covers docs/06 §2.1 (.co.th pairs) plus the other
// multi-label public suffixes called out in risk #1 (.ac.th, .or.th,
// .com.au), port stripping, case folding and IP passthrough.
func TestExtractRootDomain(t *testing.T) {
	cases := []struct {
		name    string
		host    string
		want    string
		wantErr bool
	}{
		{"blog subdomain .co.th", "blog.example.co.th", "example.co.th", false},
		{"shop subdomain .co.th", "shop.example.co.th", "example.co.th", false},
		{"apex .co.th", "example.co.th", "example.co.th", false},
		{"other apex .co.th", "other.co.th", "other.co.th", false},
		{"deep subdomain .co.th", "a.b.c.example.co.th", "example.co.th", false},
		{".ac.th", "www.cmu.ac.th", "cmu.ac.th", false},
		{".or.th", "www.redcross.or.th", "redcross.or.th", false},
		{".com.au subdomain", "shop.example.com.au", "example.com.au", false},
		{".com.au apex", "example.com.au", "example.com.au", false},
		{".com", "www.example.com", "example.com", false},
		{"uppercase", "WWW.Example.COM", "example.com", false},
		{"uppercase .co.th with port", "SHOP.Example.CO.TH:8080", "example.co.th", false},
		{"port 443", "blog.example.co.th:443", "example.co.th", false},
		{"port 80", "example.com:80", "example.com", false},
		{"trailing DNS dot", "example.co.th.", "example.co.th", false},
		{"surrounding space", "  example.co.th  ", "example.co.th", false},
		{"ipv4 passthrough", "192.168.1.1", "192.168.1.1", false},
		{"ipv4 with port", "192.168.1.1:8080", "192.168.1.1", false},
		{"ipv6 passthrough", "::1", "::1", false},
		{"ipv6 bracketed with port", "[2001:db8::1]:443", "2001:db8::1", false},
		{"ipv6 bracketed bare", "[::1]", "::1", false},
		{"empty host", "", "", true},
		{"public suffix alone", "co.th", "", true},
		{"single label", "localhost", "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ExtractRootDomain(tc.host)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("ExtractRootDomain(%q) = %q, want error", tc.host, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("ExtractRootDomain(%q) unexpected error: %v", tc.host, err)
			}
			if got != tc.want {
				t.Fatalf("ExtractRootDomain(%q) = %q, want %q", tc.host, got, tc.want)
			}
		})
	}
}

// TestExtractRootDomainThaiPairs asserts the exact docs/06 §2.1 relations:
// blog/shop subdomains share one root, example.co.th and other.co.th do not.
func TestExtractRootDomainThaiPairs(t *testing.T) {
	blog, err := ExtractRootDomain("blog.example.co.th")
	if err != nil {
		t.Fatal(err)
	}
	shop, err := ExtractRootDomain("shop.example.co.th")
	if err != nil {
		t.Fatal(err)
	}
	if blog != shop || blog != "example.co.th" {
		t.Fatalf("blog=%q shop=%q, want both example.co.th (same root)", blog, shop)
	}
	other, err := ExtractRootDomain("other.co.th")
	if err != nil {
		t.Fatal(err)
	}
	if blog == other {
		t.Fatalf("example.co.th and other.co.th must be different roots, both %q", blog)
	}
}

// TestNormalizeCrawlURL covers docs/06 §2.1 (tracking params + fragment
// stripping), the full B17 tracking list, query sorting, scheme/host
// canonicalization and rejection of non-http(s) inputs.
func TestNormalizeCrawlURL(t *testing.T) {
	cases := []struct {
		name    string
		in      string
		want    string
		wantErr bool
	}{
		{
			name: "plain URL unchanged",
			in:   "https://example.com/page",
			want: "https://example.com/page",
		},
		{
			name: "fragment dropped",
			in:   "https://example.com/page#section",
			want: "https://example.com/page",
		},
		{
			name: "utm_source fbclid and fragment (docs/06 case)",
			in:   "https://example.com/p?utm_source=newsletter&fbclid=abc123#section",
			want: "https://example.com/p",
		},
		{
			name: "full B17 tracking list stripped, keep param survives",
			in:   "https://example.com/p?utm_source=a&utm_medium=b&utm_campaign=c&utm_term=d&utm_content=e&fbclid=f&gclid=g&mc_cid=h&mc_eid=i&ref=j&keep=1",
			want: "https://example.com/p?keep=1",
		},
		{
			name: "remaining params sorted alphabetically",
			in:   "https://example.com/p?b=2&a=1&c=3",
			want: "https://example.com/p?a=1&b=2&c=3",
		},
		{
			name: "tracking + fragment + sorting combined",
			in:   "https://example.com/p?z=9&utm_medium=x&a=1&gclid=y#frag",
			want: "https://example.com/p?a=1&z=9",
		},
		{
			name: "tracking key case-insensitive",
			in:   "https://example.com/p?UTM_Source=x&Keep=1",
			want: "https://example.com/p?Keep=1",
		},
		{
			name: "scheme and host lowercased, path case kept",
			in:   "HTTPS://WWW.Example.COM/Case/Path",
			want: "https://www.example.com/Case/Path",
		},
		{
			name: "html page kept",
			in:   "https://example.com/index.html",
			want: "https://example.com/index.html",
		},
		{
			name: "php page with query kept",
			in:   "https://example.com/page.php?id=2",
			want: "https://example.com/page.php?id=2",
		},
		{
			name: "extensionless path kept",
			in:   "https://example.com/about",
			want: "https://example.com/about",
		},
		{
			name:    "empty URL rejected",
			in:      "",
			wantErr: true,
		},
		{
			name:    "ftp rejected",
			in:      "ftp://example.com/file",
			wantErr: true,
		},
		{
			name:    "mailto rejected",
			in:      "mailto:user@example.com",
			wantErr: true,
		},
		{
			name:    "missing host rejected",
			in:      "https:///path",
			wantErr: true,
		},
		{
			name:    "unparseable URL rejected",
			in:      "https://example.com/%zz",
			wantErr: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := NormalizeCrawlURL(tc.in)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("NormalizeCrawlURL(%q) = %q, want error", tc.in, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("NormalizeCrawlURL(%q) unexpected error: %v", tc.in, err)
			}
			if got != tc.want {
				t.Fatalf("NormalizeCrawlURL(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

// TestNormalizeCrawlURLExtensions rejects every non-page extension from
// docs/04 §2.1, in lower and upper case.
func TestNormalizeCrawlURLExtensions(t *testing.T) {
	exts := []string{
		"jpg", "jpeg", "png", "gif", "webp", "svg", "ico",
		"pdf", "zip", "rar", "mp4", "mp3", "css", "js", "woff2",
	}
	for _, ext := range exts {
		for _, e := range []string{ext, strings.ToUpper(ext)} {
			in := "https://example.com/assets/file." + e
			t.Run(e, func(t *testing.T) {
				if got, err := NormalizeCrawlURL(in); err == nil {
					t.Fatalf("NormalizeCrawlURL(%q) = %q, want error for non-page extension", in, got)
				}
			})
		}
	}
}

// TestNormalizeCrawlURLLength pins the 250-character boundary: exactly 250
// is accepted, 251 is rejected. The cap applies to the normalized URL, so a
// raw URL over 250 that shrinks below the cap after tracking stripping is
// accepted (the infinite-trap guard targets the queued URL).
func TestNormalizeCrawlURLLength(t *testing.T) {
	prefix := "https://example.com/" // 20 chars
	atLimit := prefix + strings.Repeat("a", 250-len(prefix))
	if len(atLimit) != 250 {
		t.Fatalf("test fixture length = %d, want 250", len(atLimit))
	}
	if got, err := NormalizeCrawlURL(atLimit); err != nil || got != atLimit {
		t.Fatalf("250-char URL: got %q, err %v; want accepted unchanged", got, err)
	}
	overLimit := atLimit + "a"
	if got, err := NormalizeCrawlURL(overLimit); err == nil {
		t.Fatalf("251-char URL accepted as %q, want rejection", got)
	}
	longTracking := prefix + strings.Repeat("p", 100) + "?utm_source=" + strings.Repeat("x", 200)
	if len(longTracking) <= 250 {
		t.Fatalf("test fixture must start over 250 chars, got %d", len(longTracking))
	}
	want := prefix + strings.Repeat("p", 100)
	if got, err := NormalizeCrawlURL(longTracking); err != nil || got != want {
		t.Fatalf("long tracking URL: got %q, err %v; want %q after stripping", got, err, want)
	}
}
