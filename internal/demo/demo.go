// Package demo is a scripted, offline world for screenshots and for trying
// the interface: bounatsa --demo touches neither the network nor the config
// file. Every address in it is from a range reserved for documentation.
package demo

import (
	"context"
	"fmt"
	"math/rand/v2"
	"net/netip"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/gobyte-software/bounatsa/internal/checks"
	"github.com/gobyte-software/bounatsa/internal/config"
	"github.com/gobyte-software/bounatsa/internal/ip"
	"github.com/gobyte-software/bounatsa/internal/status"
	"github.com/gobyte-software/bounatsa/internal/statuspage"
)

// The script, in time since the world was made.
const (
	incidentAt = 7 * time.Second  // a provider reports an incident
	moveAt     = 15 * time.Second // the public IPv4 address changes
	outageAt   = 24 * time.Second // one check goes down
	outageEnd  = 34 * time.Second
)

// World is the demo's fake internet.
type World struct {
	start time.Time

	mu  sync.Mutex
	rng *rand.Rand
}

// New starts the script now.
func New() *World {
	return &World{start: time.Now(), rng: rand.New(rand.NewPCG(7, 11))}
}

func (w *World) elapsed() time.Duration { return time.Since(w.start) }

// jitter returns a latency near base, with the odd spike.
func (w *World) jitter(base time.Duration) time.Duration {
	w.mu.Lock()
	defer w.mu.Unlock()
	d := time.Duration(float64(base) * (0.8 + 0.4*w.rng.Float64()))
	if w.rng.IntN(12) == 0 {
		d *= 2
	}
	return d
}

// Config is the dashboard the demo shows. Intervals are short so that
// things happen while you watch.
func Config() config.Config {
	every := func(d time.Duration) config.Duration { return config.Duration(d) }
	check := func(name, kind, target string) config.Check {
		return config.Check{
			Name: name, Type: kind, Target: target,
			Interval: every(time.Second), Timeout: every(5 * time.Second),
		}
	}
	page := func(name, url string) config.Provider {
		return config.Provider{
			Name: name, Type: "statuspage", URL: url,
			Interval: every(3 * time.Second), Timeout: every(5 * time.Second),
		}
	}
	return config.Config{
		Network: config.Network{Interval: every(3 * time.Second), Timeout: every(5 * time.Second)},
		Providers: []config.Provider{
			page("GitHub", "https://status.github.example"),
			page("Cloudflare", "https://status.cloudflare.example"),
			page("Stripe", "https://status.stripe.example"),
		},
		Checks: []config.Check{
			check("Website", checks.HTTP, "https://www.example.com"),
			check("API", checks.HTTP, "https://api.example.com/health"),
			check("Database", checks.TCP, "db.example.com:5432"),
			check("Mail DNS", checks.DNS, "mail.example.com"),
		},
	}
}

var (
	home = netip.MustParseAddr("203.0.113.7")
	away = netip.MustParseAddr("198.51.100.24")
	six  = netip.MustParseAddr("2001:db8:4a0:1c::7")
)

// Public implements the UI's IP client.
func (w *World) Public(_ context.Context, fam ip.Family) (netip.Addr, error) {
	time.Sleep(w.jitter(350 * time.Millisecond))
	switch {
	case fam == ip.V6:
		return six, nil
	case w.elapsed() >= moveAt:
		return away, nil
	}
	return home, nil
}

// Info implements the UI's IP client.
func (w *World) Info(_ context.Context, addr netip.Addr) (ip.Info, error) {
	time.Sleep(w.jitter(450 * time.Millisecond))
	if addr == away {
		return ip.Info{ISP: "Meltemi VPN", ASN: "AS64511", City: "Frankfurt", Country: "Germany", CountryCode: "DE"}, nil
	}
	return ip.Info{ISP: "Aegean Broadband", ASN: "AS64500", City: "Athens", Country: "Greece", CountryCode: "GR"}, nil
}

// Adapter returns the fake status page for any provider type.
func (w *World) Adapter(string) (statuspage.Adapter, error) { return pages{w}, nil }

type pages struct{ w *World }

func (p pages) Fetch(_ context.Context, url string) (statuspage.Summary, error) {
	w := p.w
	time.Sleep(w.jitter(600 * time.Millisecond))

	names := []string{"API", "Dashboard", "Webhooks", "Checkout"}
	switch {
	case strings.Contains(url, "github"):
		names = []string{"Git Operations", "API Requests", "Actions", "Pull Requests", "Pages", "Packages"}
	case strings.Contains(url, "cloudflare"):
		names = []string{"CDN/Cache", "DNS", "Workers", "Pages", "Dashboard", "API"}
	}
	sum := statuspage.Summary{Level: status.Up, Description: "All Systems Operational", UpdatedAt: time.Now()}
	for _, n := range names {
		sum.Components = append(sum.Components, statuspage.Component{Name: n, Level: status.Up, Status: "operational"})
	}
	if !strings.Contains(url, "cloudflare") || w.elapsed() < incidentAt {
		return sum, nil
	}

	began := w.start.Add(incidentAt)
	sum.Level, sum.Description = status.Degraded, "Partially Degraded Service"
	sum.Components[0].Level, sum.Components[0].Status = status.Degraded, "degraded performance"
	sum.Incidents = []statuspage.Incident{{
		Name: "Elevated latency in Southern Europe", Level: status.Degraded, Status: "identified",
		URL: url + "/incidents/demo", StartedAt: began.Add(-22 * time.Minute), UpdatedAt: began,
		Components: []string{"CDN/Cache"},
		Updates: []statuspage.Update{
			{Status: "identified", At: began.Add(-6 * time.Minute), Body: "A congested transit link has been identified as the cause. Traffic is being moved to other paths, and latency is already improving for most visitors."},
			{Status: "investigating", At: began.Add(-22 * time.Minute), Body: "We are investigating slower responses for visitors routed through Athens and Sofia."},
		},
	}}
	sum.Maintenances = []statuspage.Maintenance{{
		Name: "Scheduled maintenance in Athens (ATH)", Status: "scheduled",
		From: time.Now().Add(49 * time.Hour).Truncate(time.Hour), Until: time.Now().Add(52 * time.Hour).Truncate(time.Hour),
		Components: []string{"CDN/Cache"},
	}}
	return sum, nil
}

// Check stands in for running a real check.
func (w *World) Check(_ context.Context, c config.Check) checks.Result {
	res := checks.Result{Level: status.Up, At: time.Now()}
	switch c.Type {
	case checks.TCP:
		res.Latency = w.jitter(9 * time.Millisecond)
		res.RemoteAddr = "192.0.2.40:5432"
		if e := w.elapsed(); c.Name == "Database" && e >= outageAt && e < outageEnd {
			time.Sleep(200 * time.Millisecond)
			return checks.Result{Level: status.Down, At: time.Now(), Err: fmt.Errorf("dial tcp 192.0.2.40:5432: connect: %w", syscall.ECONNREFUSED)}
		}
	case checks.DNS:
		res.Latency = w.jitter(14 * time.Millisecond)
		res.Addrs = []string{"192.0.2.25", "192.0.2.26"}
	default:
		base, days := 48*time.Millisecond, 71
		if c.Name == "API" {
			base, days = 120*time.Millisecond, 38
		}
		res.Latency = w.jitter(base)
		res.StatusCode, res.Proto, res.RemoteAddr = 200, "HTTP/2.0", "192.0.2.10:443"
		res.CertExpiry = time.Now().Add(time.Duration(days)*24*time.Hour + time.Hour)
		res.CertIssuer = "Example Trust CA"
	}
	time.Sleep(res.Latency)
	return res
}
