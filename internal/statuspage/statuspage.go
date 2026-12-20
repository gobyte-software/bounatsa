// Package statuspage reads third-party status pages. Adapter is the seam for
// page types; the Atlassian Statuspage API is the one implemented so far.
package statuspage

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gobyte-software/bounatsa/internal/status"
)

// Adapter fetches the current state of one kind of status page. To support
// another kind (PagerDuty, Uptime Kuma), implement Adapter and add it to
// NewAdapter.
type Adapter interface {
	// Fetch returns the page's current state. baseURL is the page address
	// from the config, without a trailing slash.
	Fetch(ctx context.Context, baseURL string) (Summary, error)
}

// NewAdapter returns the adapter for a provider type from the config.
func NewAdapter(kind string, hc *http.Client, userAgent string) (Adapter, error) {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "", "statuspage":
		return &Atlassian{HTTP: hc, UserAgent: userAgent}, nil
	}
	return nil, fmt.Errorf("unknown type %q", kind)
}

// Summary is the state of a status page at one moment, in terms every
// adapter can fill in.
type Summary struct {
	Name         string
	Level        status.Level
	Description  string // the page's own headline, e.g. "All Systems Operational"
	Components   []Component
	Incidents    []Incident    // open incidents only
	Maintenances []Maintenance // in progress or planned
	UpdatedAt    time.Time
}

// Component is one part of a service.
type Component struct {
	Name    string
	Group   string // the name of the group it belongs to, if any
	IsGroup bool   // a heading for other components, not a service itself
	Level   status.Level
	Status  string // human-readable, e.g. "partial outage"
}

// Incident is an open incident.
type Incident struct {
	Name       string
	Level      status.Level
	Status     string // e.g. "investigating"
	URL        string
	StartedAt  time.Time
	UpdatedAt  time.Time
	Components []string
	Updates    []Update // newest first
}

// Maintenance is a planned or ongoing maintenance window.
type Maintenance struct {
	Name       string
	Status     string // e.g. "scheduled", "in progress"
	URL        string
	From       time.Time
	Until      time.Time
	Components []string
	Updates    []Update // newest first
}

// InProgress reports whether the maintenance is happening at the given time.
func (m Maintenance) InProgress(now time.Time) bool {
	if m.Status == "in progress" || m.Status == "verifying" {
		return true
	}
	return !m.From.IsZero() && !now.Before(m.From) && (m.Until.IsZero() || now.Before(m.Until))
}

// Update is one message posted to an incident or maintenance.
type Update struct {
	Status string
	Body   string
	At     time.Time
}

// Affected returns the components that are not fully operational, leaving
// out group headings.
func (s Summary) Affected() []Component {
	var out []Component
	for _, c := range s.Components {
		if !c.IsGroup && c.Level != status.Up {
			out = append(out, c)
		}
	}
	return out
}

// Watch narrows a summary to the named components, for pages that cover far
// more than you depend on: the level becomes the worst among them, and only
// incidents and maintenance touching them are kept. Names match without
// regard to case. Names that match nothing are returned in missing.
func (s Summary) Watch(names []string) (out Summary, missing []string) {
	if len(names) == 0 {
		return s, nil
	}
	want := make(map[string]bool, len(names))
	for _, n := range names {
		want[fold(n)] = false
	}

	out = s
	out.Components = nil
	levels := []status.Level{}
	for _, c := range s.Components {
		if _, ok := want[fold(c.Name)]; !ok {
			continue
		}
		want[fold(c.Name)] = true
		out.Components = append(out.Components, c)
		levels = append(levels, c.Level)
	}
	for _, n := range names {
		if !want[fold(n)] {
			missing = append(missing, n)
		}
	}

	touches := func(components []string) bool {
		for _, c := range components {
			if want[fold(c)] {
				return true
			}
		}
		return false
	}
	out.Incidents = nil
	for _, i := range s.Incidents {
		if touches(i.Components) {
			out.Incidents = append(out.Incidents, i)
			levels = append(levels, i.Level)
		}
	}
	out.Maintenances = nil
	for _, m := range s.Maintenances {
		if touches(m.Components) {
			out.Maintenances = append(out.Maintenances, m)
		}
	}

	out.Level = status.Worst(levels...)
	if len(out.Components) == 0 {
		out.Level = status.Unknown
	}
	affected := len(out.Affected())
	switch {
	case out.Level == status.Up:
		out.Description = "Operational"
	case affected > 0:
		out.Description = fmt.Sprintf("%d of %d watched components affected", affected, len(out.Components))
	case len(out.Incidents) > 0:
		out.Description = "Open incident"
	default:
		out.Description = ""
	}
	return out, missing
}

func fold(s string) string { return strings.ToLower(strings.TrimSpace(s)) }
