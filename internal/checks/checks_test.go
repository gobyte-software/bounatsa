package checks

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gobyte-software/bounatsa/internal/config"
	"github.com/gobyte-software/bounatsa/internal/errtext"
	"github.com/gobyte-software/bounatsa/internal/status"
)

func httpCheck(target string, expect int) config.Check {
	return config.Check{Type: HTTP, Target: target, ExpectStatus: expect}
}

func statusHandler(code int) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code) }
}

func serve(t *testing.T, h http.HandlerFunc) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv
}

// closedAddr returns a local address nothing is listening on.
func closedAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	return addr
}

func TestHTTPUp(t *testing.T) {
	var ua string
	srv := serve(t, func(w http.ResponseWriter, r *http.Request) { ua = r.UserAgent() })

	res := (&Runner{UserAgent: "bounatsa/test"}).Run(context.Background(), httpCheck(srv.URL, 0))
	if res.Level != status.Up || res.Err != nil {
		t.Fatalf("result = %+v", res)
	}
	if res.StatusCode != 200 || res.Latency <= 0 || res.At.IsZero() {
		t.Errorf("status = %d, latency = %v, at = %v", res.StatusCode, res.Latency, res.At)
	}
	if res.RemoteAddr != srv.Listener.Addr().String() {
		t.Errorf("RemoteAddr = %q, want %q", res.RemoteAddr, srv.Listener.Addr())
	}
	if _, ok := res.CertDaysLeft(time.Now()); ok {
		t.Error("plain HTTP reported a certificate")
	}
	if ua != "bounatsa/test" {
		t.Errorf("User-Agent = %q", ua)
	}
}

func TestHTTPStatusExpectations(t *testing.T) {
	tests := []struct {
		name    string
		serves  int
		expect  int
		want    status.Level
		wantErr string
	}{
		{"any 2xx by default", 204, 0, status.Up, ""},
		{"5xx by default", 503, 0, status.Down, "got 503 Service Unavailable"},
		{"4xx by default", 404, 0, status.Down, "got 404 Not Found"},
		{"expected error status", 404, 404, status.Up, ""},
		{"wrong status", 200, 204, status.Down, "got 200, expected 204"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := serve(t, statusHandler(tt.serves))
			res := (&Runner{}).Run(context.Background(), httpCheck(srv.URL, tt.expect))
			if res.Level != tt.want {
				t.Errorf("level = %v, want %v (err %v)", res.Level, tt.want, res.Err)
			}
			if tt.wantErr != "" && (res.Err == nil || res.Err.Error() != tt.wantErr) {
				t.Errorf("err = %v, want %q", res.Err, tt.wantErr)
			}
			if res.StatusCode != tt.serves {
				t.Errorf("StatusCode = %d, want %d", res.StatusCode, tt.serves)
			}
		})
	}
}

func TestHTTPFollowsRedirects(t *testing.T) {
	srv := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/home" {
			http.Redirect(w, r, "/home", http.StatusMovedPermanently)
		}
	})
	res := (&Runner{}).Run(context.Background(), httpCheck(srv.URL, 200))
	if res.Level != status.Up || res.FinalURL != srv.URL+"/home" {
		t.Errorf("level = %v, FinalURL = %q, err = %v", res.Level, res.FinalURL, res.Err)
	}
}

func tlsServer(t *testing.T) (*httptest.Server, *tls.Config) {
	t.Helper()
	srv := httptest.NewTLSServer(statusHandler(200))
	t.Cleanup(srv.Close)
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	return srv, &tls.Config{RootCAs: pool}
}

func TestHTTPSReportsCertificateExpiry(t *testing.T) {
	srv, trust := tlsServer(t)
	res := (&Runner{TLS: trust}).Run(context.Background(), httpCheck(srv.URL, 0))
	if res.Level != status.Up {
		t.Fatalf("level = %v, err = %v", res.Level, res.Err)
	}
	if !res.CertExpiry.Equal(srv.Certificate().NotAfter) {
		t.Errorf("CertExpiry = %v, want %v", res.CertExpiry, srv.Certificate().NotAfter)
	}
	days, ok := res.CertDaysLeft(time.Now())
	if !ok || days <= 0 {
		t.Errorf("CertDaysLeft = %d, %v", days, ok)
	}
	if want, _ := res.CertDaysLeft(res.CertExpiry.Add(-36 * time.Hour)); want != 1 {
		t.Errorf("36 hours before expiry = %d days, want 1", want)
	}
}

func TestHTTPSCertificateNearExpiryIsDegraded(t *testing.T) {
	srv, trust := tlsServer(t)
	days := int(time.Until(srv.Certificate().NotAfter).Hours() / 24)

	res := (&Runner{TLS: trust, CertWarnDays: days + 10}).Run(context.Background(), httpCheck(srv.URL, 0))
	if res.Level != status.Degraded || res.Err != nil {
		t.Fatalf("level = %v, err = %v", res.Level, res.Err)
	}
	if want := fmt.Sprintf("certificate expires in %d days", days); res.Warning != want {
		t.Errorf("Warning = %q, want %q", res.Warning, want)
	}
}

func TestHTTPSUntrustedCertificateIsDown(t *testing.T) {
	srv, _ := tlsServer(t)
	res := (&Runner{}).Run(context.Background(), httpCheck(srv.URL, 0))
	if res.Level != status.Down {
		t.Fatalf("level = %v", res.Level)
	}
	if got := errtext.Short(res.Err); got != "TLS certificate not trusted" {
		t.Errorf("message = %q", got)
	}
}

func TestHTTPTargetWithoutSchemeUsesHTTPS(t *testing.T) {
	srv, trust := tlsServer(t)
	target := strings.TrimPrefix(srv.URL, "https://")
	res := (&Runner{TLS: trust}).Run(context.Background(), httpCheck(target, 0))
	if res.Level != status.Up {
		t.Errorf("level = %v, err = %v", res.Level, res.Err)
	}
}

func TestHTTPTimeout(t *testing.T) {
	release := make(chan struct{})
	srv := serve(t, func(http.ResponseWriter, *http.Request) { <-release })
	t.Cleanup(func() { close(release) })

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	res := (&Runner{}).Run(ctx, httpCheck(srv.URL, 0))
	if res.Level != status.Down || errtext.Short(res.Err) != "timed out" {
		t.Errorf("level = %v, message = %q", res.Level, errtext.Short(res.Err))
	}
}

func TestHTTPConnectionRefused(t *testing.T) {
	res := (&Runner{}).Run(context.Background(), httpCheck("http://"+closedAddr(t), 0))
	if res.Level != status.Down || errtext.Short(res.Err) != "connection refused" {
		t.Errorf("level = %v, message = %q", res.Level, errtext.Short(res.Err))
	}
}

func TestTCP(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })

	res := (&Runner{}).Run(context.Background(), config.Check{Type: TCP, Target: ln.Addr().String()})
	if res.Level != status.Up || res.Latency <= 0 || res.RemoteAddr != ln.Addr().String() {
		t.Errorf("open port: %+v", res)
	}

	res = (&Runner{}).Run(context.Background(), config.Check{Type: TCP, Target: closedAddr(t)})
	if res.Level != status.Down || errtext.Short(res.Err) != "connection refused" {
		t.Errorf("closed port: level = %v, message = %q", res.Level, errtext.Short(res.Err))
	}
}

func TestDNS(t *testing.T) {
	res := (&Runner{}).Run(context.Background(), config.Check{Type: DNS, Target: "localhost"})
	if res.Level != status.Up || len(res.Addrs) == 0 {
		t.Errorf("localhost: %+v", res)
	}

	// A resolver that always fails stands in for a name that does not exist,
	// so the test needs no network.
	broken := &net.Resolver{
		PreferGo: true,
		Dial: func(context.Context, string, string) (net.Conn, error) {
			return nil, &net.DNSError{Err: "no such host", Name: "nowhere.invalid", IsNotFound: true}
		},
	}
	res = (&Runner{Resolver: broken}).Run(context.Background(), config.Check{Type: DNS, Target: "nowhere.invalid"})
	if res.Level != status.Down || res.Err == nil {
		t.Errorf("failing resolver: %+v", res)
	}
}

func TestInvalidCheckIsDownNotAPanic(t *testing.T) {
	for _, c := range []config.Check{
		{Type: "ping", Target: "example.com"},
		{Type: TCP, Target: "example.com"},
		{Type: HTTP, Target: ""},
	} {
		res := (&Runner{}).Run(context.Background(), c)
		if res.Level != status.Down || res.Err == nil || res.At.IsZero() {
			t.Errorf("%+v: result = %+v", c, res)
		}
	}
}

func TestValidate(t *testing.T) {
	tests := []struct {
		check   config.Check
		wantErr string
	}{
		{config.Check{Type: HTTP, Target: "https://example.com/health"}, ""},
		{config.Check{Type: HTTP, Target: "example.com"}, ""},
		{config.Check{Type: HTTP, Target: "http://localhost:8080", ExpectStatus: 204}, ""},
		{config.Check{Type: HTTP, Target: "ftp://example.com"}, "http:// or https://"},
		{config.Check{Type: HTTP, Target: "https://"}, "not a URL"},
		{config.Check{Type: HTTP, Target: "example.com", ExpectStatus: 42}, "between 100 and 599"},
		{config.Check{Type: TCP, Target: "example.com:443"}, ""},
		{config.Check{Type: TCP, Target: "[::1]:22"}, ""},
		{config.Check{Type: TCP, Target: "example.com"}, "host:port"},
		{config.Check{Type: TCP, Target: ":443"}, "host:port"},
		{config.Check{Type: TCP, Target: "example.com:http"}, "port must be"},
		{config.Check{Type: TCP, Target: "example.com:70000"}, "port must be"},
		{config.Check{Type: DNS, Target: "example.com"}, ""},
		{config.Check{Type: DNS, Target: "https://example.com"}, "host name"},
		{config.Check{Type: DNS, Target: "  "}, "target is empty"},
		{config.Check{Type: "ping", Target: "example.com"}, `unknown type "ping"`},
	}
	for _, tt := range tests {
		err := Validate(tt.check)
		switch {
		case tt.wantErr == "" && err != nil:
			t.Errorf("%+v: unexpected error %v", tt.check, err)
		case tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)):
			t.Errorf("%+v: err = %v, want it to mention %q", tt.check, err, tt.wantErr)
		}
	}
}
