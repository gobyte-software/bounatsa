package statuspage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/gobyte-software/bounatsa/internal/clean"
	"github.com/gobyte-software/bounatsa/internal/status"
)

// Atlassian reads pages hosted on Atlassian Statuspage through the public
// /api/v2/summary.json endpoint, which needs no key.
type Atlassian struct {
	HTTP      *http.Client // nil means http.DefaultClient
	UserAgent string
}

const (
	summaryPath = "/api/v2/summary.json"
	// Large pages list hundreds of components; Cloudflare's is about 200 KB.
	maxSummaryBytes = 8 << 20
)

// The wire format, limited to what we use.
type (
	apiSummary struct {
		Page struct {
			Name      string    `json:"name"`
			UpdatedAt time.Time `json:"updated_at"`
		} `json:"page"`
		Status *struct {
			Indicator   string `json:"indicator"`
			Description string `json:"description"`
		} `json:"status"`
		Components   []apiComponent `json:"components"`
		Incidents    []apiEvent     `json:"incidents"`
		Maintenances []apiEvent     `json:"scheduled_maintenances"`
	}
	apiComponent struct {
		ID      string `json:"id"`
		Name    string `json:"name"`
		Status  string `json:"status"`
		Group   bool   `json:"group"`
		GroupID string `json:"group_id"`
	}
	apiEvent struct {
		Name           string     `json:"name"`
		Status         string     `json:"status"`
		Impact         string     `json:"impact"`
		Shortlink      string     `json:"shortlink"`
		StartedAt      *time.Time `json:"started_at"`
		CreatedAt      *time.Time `json:"created_at"`
		UpdatedAt      *time.Time `json:"updated_at"`
		ScheduledFor   *time.Time `json:"scheduled_for"`
		ScheduledUntil *time.Time `json:"scheduled_until"`
		Components     []struct {
			Name string `json:"name"`
		} `json:"components"`
		Updates []struct {
			Status    string     `json:"status"`
			Body      string     `json:"body"`
			CreatedAt *time.Time `json:"created_at"`
		} `json:"incident_updates"`
	}
)

// Fetch implements Adapter.
func (a *Atlassian) Fetch(ctx context.Context, baseURL string) (Summary, error) {
	url := strings.TrimRight(baseURL, "/") + summaryPath
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return Summary{}, fmt.Errorf("bad URL %q", baseURL)
	}
	req.Header.Set("Accept", "application/json")
	if a.UserAgent != "" {
		req.Header.Set("User-Agent", a.UserAgent)
	}

	hc := a.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	resp, err := hc.Do(req)
	if err != nil {
		return Summary{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return Summary{}, fmt.Errorf("%s answered %d %s", req.URL.Host, resp.StatusCode, http.StatusText(resp.StatusCode))
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxSummaryBytes))
	if err != nil {
		return Summary{}, err
	}

	var raw apiSummary
	if err := json.Unmarshal(body, &raw); err != nil || raw.Status == nil {
		return Summary{}, errors.New("not a Statuspage summary (check the url)")
	}
	return convert(raw), nil
}

func convert(raw apiSummary) Summary {
	s := Summary{
		Name:        raw.Page.Name,
		Level:       indicatorLevel(raw.Status.Indicator),
		Description: raw.Status.Description,
		UpdatedAt:   raw.Page.UpdatedAt,
	}

	groups := map[string]string{}
	for _, c := range raw.Components {
		if c.Group {
			groups[c.ID] = c.Name
		}
	}
	for _, c := range raw.Components {
		s.Components = append(s.Components, Component{
			Name:    c.Name,
			Group:   groups[c.GroupID],
			IsGroup: c.Group,
			Level:   componentLevel(c.Status),
			Status:  words(c.Status),
		})
	}

	for _, e := range raw.Incidents {
		s.Incidents = append(s.Incidents, Incident{
			Name:       e.Name,
			Level:      impactLevel(e.Impact),
			Status:     words(e.Status),
			URL:        e.Shortlink,
			StartedAt:  firstTime(e.StartedAt, e.CreatedAt),
			UpdatedAt:  firstTime(e.UpdatedAt),
			Components: e.componentNames(),
			Updates:    e.updates(),
		})
	}
	for _, e := range raw.Maintenances {
		s.Maintenances = append(s.Maintenances, Maintenance{
			Name:       e.Name,
			Status:     words(e.Status),
			URL:        e.Shortlink,
			From:       firstTime(e.ScheduledFor),
			Until:      firstTime(e.ScheduledUntil),
			Components: e.componentNames(),
			Updates:    e.updates(),
		})
	}
	scrub(&s)
	return s
}

// scrub makes every piece of text the page sent safe to draw.
func scrub(s *Summary) {
	s.Name, s.Description = clean.Text(s.Name), clean.Text(s.Description)
	for i := range s.Components {
		c := &s.Components[i]
		c.Name, c.Group, c.Status = clean.Text(c.Name), clean.Text(c.Group), clean.Text(c.Status)
	}
	updates := func(ups []Update) {
		for i := range ups {
			ups[i].Status, ups[i].Body = clean.Text(ups[i].Status), clean.Text(ups[i].Body)
		}
	}
	for i := range s.Incidents {
		e := &s.Incidents[i]
		e.Name, e.Status, e.URL = clean.Text(e.Name), clean.Text(e.Status), clean.Text(e.URL)
		clean.Texts(e.Components)
		updates(e.Updates)
	}
	for i := range s.Maintenances {
		e := &s.Maintenances[i]
		e.Name, e.Status, e.URL = clean.Text(e.Name), clean.Text(e.Status), clean.Text(e.URL)
		clean.Texts(e.Components)
		updates(e.Updates)
	}
}

func (e apiEvent) componentNames() []string {
	var names []string
	for _, c := range e.Components {
		names = append(names, c.Name)
	}
	return names
}

func (e apiEvent) updates() []Update {
	var out []Update
	for _, u := range e.Updates {
		out = append(out, Update{Status: words(u.Status), Body: strings.TrimSpace(u.Body), At: firstTime(u.CreatedAt)})
	}
	return out
}

// indicatorLevel maps the page-wide indicator. A partial ("major") outage
// still leaves the service partly working, so only "critical" reads as down.
func indicatorLevel(indicator string) status.Level {
	switch indicator {
	case "none":
		return status.Up
	case "minor", "major", "maintenance":
		return status.Degraded
	case "critical":
		return status.Down
	}
	return status.Unknown
}

func impactLevel(impact string) status.Level {
	if impact == "none" {
		// An incident is open, so it is worth a glance whatever its impact.
		return status.Degraded
	}
	return indicatorLevel(impact)
}

func componentLevel(s string) status.Level {
	switch s {
	case "operational":
		return status.Up
	case "degraded_performance", "partial_outage", "under_maintenance":
		return status.Degraded
	case "major_outage":
		return status.Down
	}
	return status.Unknown
}

// words turns an API token like "partial_outage" into "partial outage".
func words(token string) string { return strings.ReplaceAll(token, "_", " ") }

func firstTime(ts ...*time.Time) time.Time {
	for _, t := range ts {
		if t != nil && !t.IsZero() {
			return *t
		}
	}
	return time.Time{}
}
