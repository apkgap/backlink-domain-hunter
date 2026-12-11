package httpx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func okResponse(req *http.Request, body string) *http.Response {
	return &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader(body)),
		Header:     make(http.Header),
		Request:    req,
	}
}

func TestChromeTransportHTTPUsesFallbackWithoutDial(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "plain")
	}))
	defer srv.Close()
	tr := NewChromeTransport(WithDialTLS(func(_ context.Context, _, _ string) (net.Conn, string, error) {
		t.Error("impersonated dial attempted for a plain http URL")
		return nil, "", errors.New("unexpected dial")
	}))
	resp, err := (&http.Client{Transport: tr}).Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(body) != "plain" {
		t.Fatalf("body = %q, want plain", body)
	}
}

func TestChromeTransportFallsBackOnDialErrorAndLogsOnce(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	defer slog.SetDefault(prev)

	var calls atomic.Int32
	fallback := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		calls.Add(1)
		return okResponse(req, "standard"), nil
	})
	dialErr := errors.New("impersonated dial refused")
	tr := NewChromeTransport(
		WithDialTLS(func(_ context.Context, _, _ string) (net.Conn, string, error) {
			return nil, "", dialErr
		}),
		WithFallbackTransport(fallback),
	)
	client := &http.Client{Transport: tr}
	for i := 0; i < 2; i++ {
		resp, err := client.Get("https://dial-fail.example/page")
		if err != nil {
			t.Fatalf("request %d: %v", i, err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if string(body) != "standard" {
			t.Fatalf("request %d body = %q, want the standard fallback response", i, body)
		}
	}
	if calls.Load() != 2 {
		t.Fatalf("fallback calls = %d, want 2 (one per request)", calls.Load())
	}
	if n := strings.Count(buf.String(), "chrome TLS impersonation dial failed"); n != 1 {
		t.Fatalf("fallback warnings logged %d times, want exactly 1", n)
	}
}

func TestChromeTransportServesHTTP1(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "proto=%s", r.Proto)
	}))
	srv.EnableHTTP2 = false
	srv.StartTLS()
	defer srv.Close()
	tr := NewChromeTransport(WithDialTLS(chromeDialTLS(true)))
	resp, err := (&http.Client{Transport: tr}).Get(srv.URL + "/h1")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(body) != "proto=HTTP/1.1" {
		t.Fatalf("body = %q, want proto=HTTP/1.1", body)
	}
}

func TestChromeTransportServesH2(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "proto=%s", r.Proto)
	}))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	defer srv.Close()
	tr := NewChromeTransport(WithDialTLS(chromeDialTLS(true)))
	resp, err := (&http.Client{Transport: tr}).Get(srv.URL + "/h2")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(body) != "proto=HTTP/2.0" {
		t.Fatalf("body = %q, want proto=HTTP/2.0", body)
	}
}

func TestChromeTransportRealNetworkProbe(t *testing.T) {
	if os.Getenv("BLH_REAL_NETWORK") != "1" {
		t.Skip("real-network probe; set BLH_REAL_NETWORK=1 to run")
	}
	client := &http.Client{Transport: NewChromeTransport(), Timeout: 20 * time.Second}
	resp, err := client.Get("https://example.com/")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
}
