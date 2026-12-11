package httpx

import (
	"context"
	"crypto/tls"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"sync"
	"time"

	utls "github.com/refraction-networking/utls"
	"golang.org/x/net/http2"
)

type DialTLSFunc func(ctx context.Context, addr, serverName string) (net.Conn, string, error)

type ChromeOption func(*ChromeTransport)

func WithDialTLS(fn DialTLSFunc) ChromeOption {
	return func(t *ChromeTransport) {
		if fn != nil {
			t.dialTLS = fn
		}
	}
}

func WithFallbackTransport(rt http.RoundTripper) ChromeOption {
	return func(t *ChromeTransport) {
		if rt != nil {
			t.fallback = rt
		}
	}
}

type ChromeTransport struct {
	dialTLS     DialTLSFunc
	fallback    http.RoundTripper
	fallbackLog sync.Once
}

func NewChromeTransport(opts ...ChromeOption) *ChromeTransport {
	t := &ChromeTransport{
		dialTLS:  chromeDialTLS(false),
		fallback: http.DefaultTransport,
	}
	for _, fn := range opts {
		fn(t)
	}
	return t
}

func chromeDialTLS(insecureSkipVerify bool) DialTLSFunc {
	return func(ctx context.Context, addr, serverName string) (net.Conn, string, error) {
		d := net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}
		tcpConn, err := d.DialContext(ctx, "tcp", addr)
		if err != nil {
			return nil, "", err
		}
		cfg := &utls.Config{
			ServerName:         serverName,
			NextProtos:         []string{"h2", "http/1.1"},
			InsecureSkipVerify: insecureSkipVerify,
		}
		uconn := utls.UClient(tcpConn, cfg, utls.HelloChrome_Auto)
		if err := uconn.HandshakeContext(ctx); err != nil {
			tcpConn.Close()
			return nil, "", err
		}
		return uconn, uconn.ConnectionState().NegotiatedProtocol, nil
	}
}

func (t *ChromeTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL == nil || req.URL.Scheme != "https" {
		return t.fallback.RoundTrip(req)
	}
	serverName := req.URL.Hostname()
	if net.ParseIP(serverName) != nil {
		serverName = ""
	}
	conn, alpn, err := t.dialTLS(req.Context(), httpsAddr(req.URL), serverName)
	if err != nil {
		t.fallbackLog.Do(func() {
			slog.Warn("httpx: chrome TLS impersonation dial failed; falling back to standard transport", "host", req.URL.Hostname(), "error", err)
		})
		return t.fallback.RoundTrip(req)
	}
	if alpn == "h2" {
		return roundTripH2(req, conn)
	}
	return roundTripH1(req, conn)
}

func httpsAddr(u *url.URL) string {
	port := u.Port()
	if port == "" {
		port = "443"
	}
	return net.JoinHostPort(u.Hostname(), port)
}

func roundTripH1(req *http.Request, conn net.Conn) (*http.Response, error) {
	tr := &http.Transport{
		DialTLSContext: func(_ context.Context, _, _ string) (net.Conn, error) {
			return conn, nil
		},
		DisableKeepAlives: true,
	}
	resp, err := tr.RoundTrip(req)
	if err != nil {
		conn.Close()
		return nil, err
	}
	return resp, nil
}

func roundTripH2(req *http.Request, conn net.Conn) (*http.Response, error) {
	tr := &http2.Transport{
		DialTLSContext: func(_ context.Context, _, _ string, _ *tls.Config) (net.Conn, error) {
			return conn, nil
		},
	}
	resp, err := tr.RoundTrip(req)
	if err != nil {
		conn.Close()
		return nil, err
	}
	resp.Body = &h2ResponseBody{ReadCloser: resp.Body, transport: tr}
	return resp, nil
}

type h2ResponseBody struct {
	io.ReadCloser
	transport *http2.Transport
	closeOnce sync.Once
}

func (b *h2ResponseBody) Close() error {
	err := b.ReadCloser.Close()
	b.closeOnce.Do(b.transport.CloseIdleConnections)
	return err
}
