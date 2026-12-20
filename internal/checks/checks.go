// Package checks runs the user's own health checks: HTTP(S), TCP connect
// and DNS resolution.
package checks

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gobyte-software/bounatsa/internal/clean"
	"github.com/gobyte-software/bounatsa/internal/config"
	"github.com/gobyte-software/bounatsa/internal/status"
)

// The check types.
const (
	HTTP = "http"
	TCP  = "tcp"
	DNS  = "dns"
)

// Kinds lists the check types in the order a form should offer them.
var Kinds = []string{HTTP, TCP, DNS}

// DefaultCertWarnDays is how close to expiry a TLS certificate may get
// before its check is shown as degraded.
const DefaultCertWarnDays = 14

// Result is the outcome of running a check once.
type Result struct {
	Level   status.Level
	Latency time.Duration // time to the answer; zero when there was none
	Err     error         // why the check is down
	Warning string        // why the check is degraded
	At      time.Time

	RemoteAddr string // the address that answered, for HTTP and TCP

	// HTTP only.
	StatusCode int
	Proto      string // e.g. "HTTP/2.0"
	FinalURL   string // where redirects ended, when they led elsewhere
	CertExpiry time.Time
	CertIssuer string

	// DNS only.
	Addrs []string
}

// CertDaysLeft returns whole days until the certificate expires, and false
// when the check saw no certificate.
func (r Result) CertDaysLeft(now time.Time) (int, bool) {
	if r.CertExpiry.IsZero() {
		return 0, false
	}
	return int(r.CertExpiry.Sub(now).Hours() / 24), true
}

// Runner runs checks. The zero value is ready to use.
type Runner struct {
	UserAgent    string
	CertWarnDays int           // zero means DefaultCertWarnDays
	TLS          *tls.Config   // nil means the system roots
	Resolver     *net.Resolver // nil means the system resolver
}

// Validate reports why a check could never work, or nil.
func Validate(c config.Check) error {
	target := strings.TrimSpace(c.Target)
	if target == "" {
		return errors.New("target is empty")
	}
	switch c.Type {
	case HTTP:
		u, err := url.Parse(httpURL(target))
		if err != nil || u.Host == "" || strings.ContainsAny(u.Host, " ") {
			return errors.New("target is not a URL (try https://example.com)")
		}
		if u.Scheme != "http" && u.Scheme != "https" {
			return errors.New("URL must start with http:// or https://")
		}
		if c.ExpectStatus != 0 && (c.ExpectStatus < 100 || c.ExpectStatus > 599) {
			return errors.New("expected status must be between 100 and 599")
		}
	case TCP:
		host, port, err := net.SplitHostPort(target)
		if err != nil || host == "" {
			return errors.New("target must be host:port (try example.com:443)")
		}
		if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
			return errors.New("port must be between 1 and 65535")
		}
	case DNS:
		if strings.ContainsAny(target, " /:") {
			return errors.New("target must be a host name (try example.com)")
		}
	default:
		return fmt.Errorf("unknown type %q (use http, tcp or dns)", c.Type)
	}
	return nil
}

// httpURL adds https:// to a target written without a scheme.
func httpURL(target string) string {
	if strings.Contains(target, "://") {
		return target
	}
	return "https://" + target
}

// Run runs one check. It never panics and always returns a result; the
// context carries the timeout.
func (r *Runner) Run(ctx context.Context, c config.Check) (res Result) {
	defer func() {
		// One broken check must never take the dashboard down with it.
		if p := recover(); p != nil {
			res = Result{Level: status.Down, Err: fmt.Errorf("check crashed: %v", p)}
		}
		res.At = time.Now()
	}()

	c.Target = strings.TrimSpace(c.Target)
	if err := Validate(c); err != nil {
		return Result{Level: status.Down, Err: err}
	}
	switch c.Type {
	case HTTP:
		return r.http(ctx, c)
	case TCP:
		return r.tcp(ctx, c)
	default:
		return r.dns(ctx, c)
	}
}

func (r *Runner) http(ctx context.Context, c config.Check) Result {
	var res Result

	// A fresh transport each run: a reused connection would hide the cost
	// of connecting, and hide a server that no longer accepts connections.
	transport := &http.Transport{
		Proxy:             http.ProxyFromEnvironment,
		TLSClientConfig:   r.TLS,
		DisableKeepAlives: true,
		ForceAttemptHTTP2: true,
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport}

	trace := &httptrace.ClientTrace{
		GotConn: func(info httptrace.GotConnInfo) {
			res.RemoteAddr = info.Conn.RemoteAddr().String()
		},
	}
	target := httpURL(c.Target)
	req, err := http.NewRequestWithContext(httptrace.WithClientTrace(ctx, trace), http.MethodGet, target, nil)
	if err != nil {
		return Result{Level: status.Down, Err: errors.New("target is not a URL")}
	}
	if r.UserAgent != "" {
		req.Header.Set("User-Agent", r.UserAgent)
	}

	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		res.Level, res.Err = status.Down, err
		return res
	}
	defer resp.Body.Close()

	res.Latency = time.Since(start)
	res.StatusCode = resp.StatusCode
	res.Proto = clean.Text(resp.Proto)
	if final := resp.Request.URL.String(); final != target {
		res.FinalURL = final
	}
	if resp.TLS != nil && len(resp.TLS.PeerCertificates) > 0 {
		cert := resp.TLS.PeerCertificates[0]
		res.CertExpiry = cert.NotAfter
		res.CertIssuer = cert.Issuer.CommonName
		if res.CertIssuer == "" && len(cert.Issuer.Organization) > 0 {
			res.CertIssuer = cert.Issuer.Organization[0]
		}
		res.CertIssuer = clean.Text(res.CertIssuer) // the server chose it
	}

	switch {
	case c.ExpectStatus != 0 && resp.StatusCode != c.ExpectStatus:
		res.Level = status.Down
		res.Err = fmt.Errorf("got %d, expected %d", resp.StatusCode, c.ExpectStatus)
	case c.ExpectStatus == 0 && (resp.StatusCode < 200 || resp.StatusCode > 299):
		res.Level = status.Down
		res.Err = fmt.Errorf("got %d %s", resp.StatusCode, http.StatusText(resp.StatusCode))
	default:
		res.Level = status.Up
		warn := r.CertWarnDays
		if warn == 0 {
			warn = DefaultCertWarnDays
		}
		if days, ok := res.CertDaysLeft(time.Now()); ok && days < warn {
			res.Level = status.Degraded
			res.Warning = "certificate expires in " + plural(days, "day")
		}
	}
	return res
}

func (r *Runner) tcp(ctx context.Context, c config.Check) Result {
	var d net.Dialer
	if r.Resolver != nil {
		d.Resolver = r.Resolver
	}
	start := time.Now()
	conn, err := d.DialContext(ctx, "tcp", c.Target)
	if err != nil {
		return Result{Level: status.Down, Err: err}
	}
	defer conn.Close()
	return Result{
		Level:      status.Up,
		Latency:    time.Since(start),
		RemoteAddr: conn.RemoteAddr().String(),
	}
}

func (r *Runner) dns(ctx context.Context, c config.Check) Result {
	resolver := r.Resolver
	if resolver == nil {
		resolver = net.DefaultResolver
	}
	start := time.Now()
	addrs, err := resolver.LookupHost(ctx, c.Target)
	if err != nil {
		return Result{Level: status.Down, Err: err}
	}
	if len(addrs) == 0 {
		return Result{Level: status.Down, Err: errors.New("no addresses")}
	}
	return Result{Level: status.Up, Latency: time.Since(start), Addrs: addrs}
}

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}
