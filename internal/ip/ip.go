// Package ip finds the public addresses this machine leaves the internet
// from, one address family at a time, and looks up who owns them.
package ip

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

// Family is an IP address family.
type Family int

// The two address families.
const (
	V4 Family = 4
	V6 Family = 6
)

func (f Family) String() string {
	if f == V6 {
		return "IPv6"
	}
	return "IPv4"
}

func (f Family) network() string {
	if f == V6 {
		return "tcp6"
	}
	return "tcp4"
}

func (f Family) matches(a netip.Addr) bool {
	if f == V6 {
		return a.Is6()
	}
	return a.Is4()
}

// ErrUnavailable means the machine has no working connectivity over the
// requested family: there is no route, no address, or nothing answered the
// connection attempt. It is the "no IPv6" case, not a provider failure.
var ErrUnavailable = errors.New("address family unavailable")

const (
	maxBody     = 64 << 10
	dialTimeout = 3 * time.Second
)

// Client looks up public addresses and their details.
type Client struct {
	ipURL     string
	infoURL   string
	userAgent string

	v4, v6, any *http.Client
}

// New returns a Client. ipURL answers with the caller's address; infoURL
// answers with JSON details for an address, with "{ip}" replaced by it.
func New(ipURL, infoURL, userAgent string) *Client {
	return &Client{
		ipURL:     ipURL,
		infoURL:   infoURL,
		userAgent: userAgent,
		v4:        newHTTPClient(V4.network()),
		v6:        newHTTPClient(V6.network()),
		any:       newHTTPClient("tcp"),
	}
}

// dialError marks a failure that happened while connecting, before any
// request was sent.
type dialError struct{ err error }

func (e *dialError) Error() string { return e.err.Error() }
func (e *dialError) Unwrap() error { return e.err }

// newHTTPClient returns a client whose every connection uses the given
// network ("tcp4", "tcp6" or "tcp"), whatever the resolver would prefer.
func newHTTPClient(network string) *http.Client {
	dialer := &net.Dialer{Timeout: dialTimeout}
	return &http.Client{
		Transport: &http.Transport{
			// A proxy would answer with its own address family and exit IP.
			Proxy: nil,
			DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
				conn, err := dialer.DialContext(ctx, network, addr)
				if err != nil {
					return nil, &dialError{err}
				}
				return conn, nil
			},
			TLSHandshakeTimeout: 5 * time.Second,
			ForceAttemptHTTP2:   true,
			// A connection kept from before a VPN came up would keep
			// reporting the old address, so always connect afresh.
			DisableKeepAlives: true,
		},
	}
}

// Public returns the public address used for connections over fam.
// It returns an error wrapping ErrUnavailable when the family has no
// connectivity.
func (c *Client) Public(ctx context.Context, fam Family) (netip.Addr, error) {
	hc := c.v4
	if fam == V6 {
		hc = c.v6
	}
	body, err := c.get(ctx, hc, c.ipURL)
	if err != nil {
		var de *dialError
		if errors.As(err, &de) {
			return netip.Addr{}, fmt.Errorf("%w: %w", ErrUnavailable, de.err)
		}
		return netip.Addr{}, err
	}
	addr, err := parseAddr(body)
	if err != nil {
		return netip.Addr{}, fmt.Errorf("%s: %w", hostOf(c.ipURL), err)
	}
	if !fam.matches(addr) {
		// Something on the path translated the connection (NAT64, a
		// transparent proxy). The address is real, but it is not ours over
		// this family.
		return netip.Addr{}, fmt.Errorf("%w: asked over %s, answered with %s", ErrUnavailable, fam, addr)
	}
	return addr, nil
}

// Info returns ownership and location details for addr.
func (c *Client) Info(ctx context.Context, addr netip.Addr) (Info, error) {
	u := strings.ReplaceAll(c.infoURL, "{ip}", addr.String())
	body, err := c.get(ctx, c.any, u)
	if err != nil {
		return Info{}, err
	}
	info, err := parseInfo(body)
	if err != nil {
		return Info{}, fmt.Errorf("%s: %w", hostOf(c.infoURL), err)
	}
	return info, nil
}

func (c *Client) get(ctx context.Context, hc *http.Client, rawURL string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, fmt.Errorf("bad URL %q", rawURL)
	}
	req.Header.Set("Accept", "application/json, text/plain;q=0.9, */*;q=0.1")
	if c.userAgent != "" {
		req.Header.Set("User-Agent", c.userAgent)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, fmt.Errorf("%s answered %d %s", req.URL.Host, resp.StatusCode, http.StatusText(resp.StatusCode))
	}
	return body, nil
}

// parseAddr reads an address from a plain-text or JSON response.
func parseAddr(body []byte) (netip.Addr, error) {
	text := strings.TrimSpace(string(body))
	if strings.HasPrefix(text, "{") {
		var m map[string]any
		if err := json.Unmarshal(body, &m); err != nil {
			return netip.Addr{}, errors.New("answer is not valid JSON")
		}
		text = str(m, "ip", "query", "origin", "address")
	}
	if fields := strings.Fields(text); len(fields) > 0 {
		text = strings.TrimSuffix(fields[0], ",")
	}
	addr, err := netip.ParseAddr(text)
	if err != nil {
		return netip.Addr{}, errors.New("answer is not an IP address")
	}
	return addr.Unmap(), nil
}

func hostOf(rawURL string) string {
	if u, err := url.Parse(rawURL); err == nil && u.Host != "" {
		return u.Host
	}
	return rawURL
}
