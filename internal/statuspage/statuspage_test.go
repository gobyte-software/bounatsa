package statuspage

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gobyte-software/bounatsa/internal/status"
)

const calm = `{
  "page": {"id": "p1", "name": "Example", "url": "https://status.example.com", "updated_at": "2026-12-18T11:14:24.661Z"},
  "status": {"indicator": "none", "description": "All Systems Operational"},
  "components": [
    {"id": "c1", "name": "API", "status": "operational", "group": false, "group_id": null},
    {"id": "c2", "name": "Website", "status": "operational", "group": false, "group_id": null}
  ],
  "incidents": [],
  "scheduled_maintenances": []
}`

const rough = `{
  "page": {"id": "p1", "name": "Example", "updated_at": "2026-12-18T11:14:24.661Z"},
  "status": {"indicator": "major", "description": "Partial System Outage"},
  "components": [
    {"id": "g1", "name": "Europe", "status": "partial_outage", "group": true, "group_id": null},
    {"id": "c1", "name": "API", "status": "partial_outage", "group": false, "group_id": null},
    {"id": "c2", "name": "Website", "status": "operational", "group": false, "group_id": null},
    {"id": "c3", "name": "Athens (ATH)", "status": "under_maintenance", "group": false, "group_id": "g1"},
    {"id": "c4", "name": "Queues", "status": "major_outage", "group": false, "group_id": null}
  ],
  "incidents": [{
    "name": "Elevated API errors", "status": "identified", "impact": "major",
    "shortlink": "https://stspg.io/abc",
    "created_at": "2026-12-18T09:00:00.000Z", "started_at": "2026-12-18T09:05:00.000Z", "updated_at": "2026-12-18T10:00:00.000Z",
    "components": [{"name": "API"}],
    "incident_updates": [
      {"status": "identified", "body": " The cause has been found. ", "created_at": "2026-12-18T10:00:00.000Z"},
      {"status": "investigating", "body": "We are looking into it.", "created_at": "2026-12-18T09:05:00.000Z"}
    ]
  }, {
    "name": "Queue backlog", "status": "investigating", "impact": "critical",
    "created_at": "2026-12-18T09:30:00.000Z", "components": [{"name": "Queues"}], "incident_updates": []
  }],
  "scheduled_maintenances": [{
    "name": "ATH on 2026-12-20", "status": "scheduled", "impact": "maintenance",
    "scheduled_for": "2026-12-20T02:00:00.000Z", "scheduled_until": "2026-12-20T06:00:00.000Z",
    "components": [{"name": "Athens (ATH)"}], "incident_updates": []
  }]
}`

func serve(t *testing.T, h http.HandlerFunc) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv
}

func page(body string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != summaryPath {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, body)
	}
}

func fetch(t *testing.T, body string) Summary {
	t.Helper()
	srv := serve(t, page(body))
	s, err := (&Atlassian{}).Fetch(context.Background(), srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestFetchCalm(t *testing.T) {
	s := fetch(t, calm)
	if s.Name != "Example" || s.Level != status.Up || s.Description != "All Systems Operational" {
		t.Errorf("summary = %+v", s)
	}
	if len(s.Components) != 2 || len(s.Incidents) != 0 || len(s.Maintenances) != 0 {
		t.Errorf("unexpected contents: %+v", s)
	}
	if want := time.Date(2026, 12, 18, 11, 14, 24, 661e6, time.UTC); !s.UpdatedAt.Equal(want) {
		t.Errorf("UpdatedAt = %v", s.UpdatedAt)
	}
}

func TestFetchRough(t *testing.T) {
	s := fetch(t, rough)

	if s.Level != status.Degraded || s.Description != "Partial System Outage" {
		t.Errorf("level = %v, description = %q", s.Level, s.Description)
	}

	athens := s.Components[3]
	if athens.Group != "Europe" || athens.Level != status.Degraded || athens.Status != "under maintenance" {
		t.Errorf("grouped component = %+v", athens)
	}
	if !s.Components[0].IsGroup {
		t.Error("group heading not marked as a group")
	}
	var affected []string
	for _, c := range s.Affected() {
		affected = append(affected, c.Name)
	}
	if want := []string{"API", "Athens (ATH)", "Queues"}; !reflect.DeepEqual(affected, want) {
		t.Errorf("Affected() = %v, want %v (no group headings)", affected, want)
	}

	if len(s.Incidents) != 2 {
		t.Fatalf("incidents = %d", len(s.Incidents))
	}
	inc := s.Incidents[0]
	if inc.Name != "Elevated API errors" || inc.Status != "identified" || inc.Level != status.Degraded || inc.URL != "https://stspg.io/abc" {
		t.Errorf("incident = %+v", inc)
	}
	if want := time.Date(2026, 12, 18, 9, 5, 0, 0, time.UTC); !inc.StartedAt.Equal(want) {
		t.Errorf("StartedAt = %v, want started_at over created_at", inc.StartedAt)
	}
	if !reflect.DeepEqual(inc.Components, []string{"API"}) {
		t.Errorf("incident components = %v", inc.Components)
	}
	if len(inc.Updates) != 2 || inc.Updates[0].Body != "The cause has been found." || inc.Updates[0].Status != "identified" {
		t.Errorf("updates = %+v", inc.Updates)
	}
	if s.Incidents[1].Level != status.Down {
		t.Errorf("critical incident level = %v", s.Incidents[1].Level)
	}
	if got := s.Incidents[1].StartedAt; got.IsZero() {
		t.Error("StartedAt did not fall back to created_at")
	}

	m := s.Maintenances[0]
	if m.Name != "ATH on 2026-12-20" || m.Status != "scheduled" {
		t.Errorf("maintenance = %+v", m)
	}
	if m.InProgress(time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC)) {
		t.Error("maintenance in progress before it starts")
	}
	if !m.InProgress(time.Date(2026, 12, 20, 3, 0, 0, 0, time.UTC)) {
		t.Error("maintenance not in progress inside its window")
	}
}

func TestIndicatorLevels(t *testing.T) {
	for indicator, want := range map[string]status.Level{
		"none": status.Up, "minor": status.Degraded, "major": status.Degraded,
		"maintenance": status.Degraded, "critical": status.Down, "sideways": status.Unknown,
	} {
		body := fmt.Sprintf(`{"page":{"name":"X"},"status":{"indicator":%q,"description":"d"}}`, indicator)
		if got := fetch(t, body).Level; got != want {
			t.Errorf("indicator %q: level = %v, want %v", indicator, got, want)
		}
	}
}

func TestFetchTrimsTrailingSlashAndSendsUserAgent(t *testing.T) {
	var ua string
	srv := serve(t, func(w http.ResponseWriter, r *http.Request) {
		ua = r.UserAgent()
		page(calm)(w, r)
	})
	if _, err := (&Atlassian{UserAgent: "bounatsa/test"}).Fetch(context.Background(), srv.URL+"/"); err != nil {
		t.Fatal(err)
	}
	if ua != "bounatsa/test" {
		t.Errorf("User-Agent = %q", ua)
	}
}

func TestFetchErrors(t *testing.T) {
	tests := []struct {
		name    string
		handler http.HandlerFunc
		want    string
	}{
		{"not a statuspage", func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) }, "answered 404"},
		{"server error", func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "x", 502) }, "answered 502"},
		{"html", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "<html>") }, "not a Statuspage summary"},
		{"other json", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, `{"ok":true}`) }, "not a Statuspage summary"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := serve(t, tt.handler)
			_, err := (&Atlassian{}).Fetch(context.Background(), srv.URL)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want it to mention %q", err, tt.want)
			}
		})
	}
}

func TestFetchHonoursTimeout(t *testing.T) {
	release := make(chan struct{})
	srv := serve(t, func(http.ResponseWriter, *http.Request) { <-release })
	t.Cleanup(func() { close(release) })

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err := (&Atlassian{}).Fetch(ctx, srv.URL)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want deadline exceeded", err)
	}
}

func TestNewAdapter(t *testing.T) {
	for _, kind := range []string{"statuspage", "Statuspage", ""} {
		if _, err := NewAdapter(kind, nil, ""); err != nil {
			t.Errorf("NewAdapter(%q): %v", kind, err)
		}
	}
	_, err := NewAdapter("pagerduty", nil, "")
	if err == nil || !strings.Contains(err.Error(), `unknown type "pagerduty"`) {
		t.Errorf("err = %v", err)
	}
}

func TestWatch(t *testing.T) {
	s := fetch(t, rough)

	t.Run("no names changes nothing", func(t *testing.T) {
		got, missing := s.Watch(nil)
		if !reflect.DeepEqual(got, s) || missing != nil {
			t.Error("Watch(nil) changed the summary")
		}
	})

	t.Run("healthy component is calm despite the page", func(t *testing.T) {
		got, missing := s.Watch([]string{"website"})
		if got.Level != status.Up || got.Description != "Operational" || len(got.Incidents) != 0 || len(missing) != 0 {
			t.Errorf("got %+v, missing %v", got, missing)
		}
	})

	t.Run("affected component keeps its incident", func(t *testing.T) {
		got, _ := s.Watch([]string{"API", "Website"})
		if got.Level != status.Degraded || got.Description != "1 of 2 watched components affected" {
			t.Errorf("level = %v, description = %q", got.Level, got.Description)
		}
		if len(got.Incidents) != 1 || got.Incidents[0].Name != "Elevated API errors" {
			t.Errorf("incidents = %+v", got.Incidents)
		}
		if len(got.Maintenances) != 0 {
			t.Errorf("maintenance for an unwatched component kept: %+v", got.Maintenances)
		}
	})

	t.Run("worst watched component wins", func(t *testing.T) {
		got, _ := s.Watch([]string{"Website", "Queues"})
		if got.Level != status.Down {
			t.Errorf("level = %v, want down", got.Level)
		}
	})

	t.Run("maintenance follows its component", func(t *testing.T) {
		got, _ := s.Watch([]string{"Athens (ATH)"})
		if len(got.Maintenances) != 1 {
			t.Errorf("maintenances = %+v", got.Maintenances)
		}
	})

	t.Run("unknown names are reported", func(t *testing.T) {
		got, missing := s.Watch([]string{"Website", "Teleporter"})
		if !reflect.DeepEqual(missing, []string{"Teleporter"}) || got.Level != status.Up {
			t.Errorf("missing = %v, level = %v", missing, got.Level)
		}
		got, _ = s.Watch([]string{"Teleporter"})
		if got.Level != status.Unknown {
			t.Errorf("nothing matched: level = %v, want unknown", got.Level)
		}
	})
}
