package crawler

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"

	"backlink-domain-hunter/internal/httpx"
	"backlink-domain-hunter/internal/models"
)

const (
	defaultFetchTimeout   = 15 * time.Second
	defaultFetchBodyLimit = 2 << 20
)

type FastFetcher struct {
	client    *http.Client
	timeout   time.Duration
	bodyLimit int64
}

type FastFetcherOption func(*FastFetcher)

func WithFetcherHTTPClient(c *http.Client) FastFetcherOption {
	return func(f *FastFetcher) {
		if c != nil {
			f.client = c
		}
	}
}

func WithFetcherStandardTransport() FastFetcherOption {
	return func(f *FastFetcher) {
		f.client = &http.Client{}
	}
}

func WithFetchTimeout(d time.Duration) FastFetcherOption {
	return func(f *FastFetcher) {
		if d > 0 {
			f.timeout = d
		}
	}
}

func WithFetchBodyLimit(n int64) FastFetcherOption {
	return func(f *FastFetcher) {
		if n > 0 {
			f.bodyLimit = n
		}
	}
}

func NewFastFetcher(opts ...FastFetcherOption) *FastFetcher {
	f := &FastFetcher{
		client:    &http.Client{Transport: httpx.NewChromeTransport()},
		timeout:   defaultFetchTimeout,
		bodyLimit: defaultFetchBodyLimit,
	}
	for _, fn := range opts {
		fn(f)
	}
	return f
}

func (f *FastFetcher) Render(ctx context.Context, rawURL string, _ models.ScanConfig) (PageResult, error) {
	ctx, cancel := context.WithTimeout(ctx, f.timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return PageResult{}, fmt.Errorf("crawler: fetch %s: %w", rawURL, err)
	}
	models.ApplyBrowserHeaders(req.Header)
	resp, err := f.client.Do(req)
	if err != nil {
		return PageResult{}, fmt.Errorf("crawler: fetch %s: %w", rawURL, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return PageResult{StatusCode: resp.StatusCode}, fmt.Errorf("crawler: fetch %s: unexpected status %d", rawURL, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, f.bodyLimit+1))
	if err != nil {
		return PageResult{}, fmt.Errorf("crawler: read body of %s: %w", rawURL, err)
	}
	if int64(len(body)) > f.bodyLimit {
		body = body[:f.bodyLimit]
		slog.WarnContext(ctx, "crawler: fetch body truncated at cap", "url", rawURL, "limit", f.bodyLimit)
	}
	finalURL := rawURL
	if resp.Request != nil && resp.Request.URL != nil {
		finalURL = resp.Request.URL.String()
	}
	return PageResult{HTML: string(body), FinalURL: finalURL, StatusCode: resp.StatusCode}, nil
}
