package ui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/exp/teatest/v2"

	"github.com/gobyte-software/bounatsa/internal/checks"
	"github.com/gobyte-software/bounatsa/internal/config"
	"github.com/gobyte-software/bounatsa/internal/ip"
	"github.com/gobyte-software/bounatsa/internal/statuspage"
)

// fakeIP is an IPClient whose answers a test can change while it runs.
type fakeIP struct {
	mu    sync.Mutex
	v4    string
	v4Err error
	v6    string
	v6Err error
	info  ip.Info
}

func (f *fakeIP) Public(_ context.Context, fam ip.Family) (netip.Addr, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, err := f.v4, f.v4Err
	if fam == ip.V6 {
		s, err = f.v6, f.v6Err
	}
	if err != nil {
		return netip.Addr{}, err
	}
	return netip.MustParseAddr(s), nil
}

func (f *fakeIP) Info(context.Context, netip.Addr) (ip.Info, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.info, nil
}

func (f *fakeIP) setV4(s string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.v4 = s
}

var athens = ip.Info{ISP: "Example Net", ASN: "AS64500", City: "Athens", Country: "Greece", CountryCode: "GR"}

func v4Only() *fakeIP {
	return &fakeIP{v4: "203.0.113.7", v6Err: fmt.Errorf("%w: no route", ip.ErrUnavailable), info: athens}
}

// fakePages is a statuspage.Adapter serving canned summaries by URL. A URL
// with no entry is calm.
type fakePages struct {
	mu   sync.Mutex
	sums map[string]statuspage.Summary
	errs map[string]error
}

func (f *fakePages) Fetch(_ context.Context, url string) (statuspage.Summary, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.errs[url]; err != nil {
		return statuspage.Summary{}, err
	}
	if sum, ok := f.sums[url]; ok {
		return sum, nil
	}
	return statuspage.Summary{Level: Up, Description: "All Systems Operational"}, nil
}

func (f *fakePages) set(url string, sum statuspage.Summary) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.sums == nil {
		f.sums = map[string]statuspage.Summary{}
	}
	f.sums[url] = sum
}

func (f *fakePages) adapter(kind string) (statuspage.Adapter, error) {
	if kind != "statuspage" {
		return nil, fmt.Errorf("unknown type %q", kind)
	}
	return f, nil
}

const (
	githubURL     = "https://www.githubstatus.com"
	cloudflareURL = "https://www.cloudflarestatus.com"
)

// troubled is a page with one open incident and planned maintenance.
func troubled() statuspage.Summary {
	return statuspage.Summary{
		Level:       Degraded,
		Description: "Partially Degraded Service",
		Components: []statuspage.Component{
			{Name: "CDN/Cache", Level: Degraded, Status: "degraded performance"},
			{Name: "DNS", Level: Up, Status: "operational"},
		},
		Incidents: []statuspage.Incident{{
			Name: "Increased HTTP Response Times", Level: Degraded, Status: "identified",
			StartedAt: time.Now().Add(-2 * time.Hour), Components: []string{"CDN/Cache"},
		}},
		Maintenances: []statuspage.Maintenance{{
			Name: "ATH on Friday", Status: "scheduled", From: time.Now().Add(24 * time.Hour),
			Until: time.Now().Add(26 * time.Hour), Components: []string{"Athens"},
		}},
	}
}

func newTestModel(c IPClient) Model {
	return newTestModelWith(c, &fakePages{}, config.Default())
}

func newTestModelWith(c IPClient, pages *fakePages, cfg config.Config) Model {
	return New(cfg, Options{IP: c, Adapter: pages.adapter, Check: (&fakeChecker{}).run, Dark: true})
}

// fakeChecker is a CheckFunc with canned results by target. A target with
// no entry is up in 42ms. It also stands in for the config file.
type fakeChecker struct {
	mu      sync.Mutex
	results map[string]checks.Result
	saved   [][]config.Check
	saveErr error
}

func (f *fakeChecker) run(_ context.Context, c config.Check) checks.Result {
	f.mu.Lock()
	defer f.mu.Unlock()
	if res, ok := f.results[c.Target]; ok {
		return res
	}
	return checks.Result{Level: Up, Latency: 42 * time.Millisecond, StatusCode: 200}
}

func (f *fakeChecker) set(target string, res checks.Result) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.results == nil {
		f.results = map[string]checks.Result{}
	}
	f.results[target] = res
}

func (f *fakeChecker) save(list []config.Check) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.saved = append(f.saved, append([]config.Check(nil), list...))
	return f.saveErr
}

func (f *fakeChecker) lastSaved() ([]config.Check, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.saved) == 0 {
		return nil, false
	}
	return f.saved[len(f.saved)-1], true
}

func checkCfg(name, kind, target string) config.Check {
	return config.Check{
		Name: name, Type: kind, Target: target,
		Interval: config.Duration(30 * time.Second), Timeout: config.Duration(5 * time.Second),
	}
}

// withChecks is a model with three checks: one up, one with a certificate
// about to expire, one down.
func withChecks(checker *fakeChecker) Model {
	cfg := config.Default()
	cfg.Checks = []config.Check{
		checkCfg("API", "http", "https://api.example.com"),
		checkCfg("Shop", "http", "https://shop.example.com"),
		checkCfg("Database", "tcp", "db.example.com:5432"),
	}
	checker.set("https://api.example.com", checks.Result{
		Level: Up, Latency: 42 * time.Millisecond, StatusCode: 200,
		CertExpiry: time.Now().Add(62*24*time.Hour + time.Hour),
	})
	checker.set("https://shop.example.com", checks.Result{
		Level: Degraded, Latency: 1200 * time.Millisecond, StatusCode: 200,
		Warning: "certificate expires in 5 days", CertExpiry: time.Now().Add(5*24*time.Hour + time.Hour),
	})
	checker.set("db.example.com:5432", checks.Result{Level: Down, Err: syscall.ECONNREFUSED})
	return New(cfg, Options{
		IP: v4Only(), Adapter: (&fakePages{}).adapter, Check: checker.run, SaveChecks: checker.save, Dark: true,
	})
}

// settle feeds the model its own commands' results until none are left,
// skipping timers. It is a tiny synchronous stand-in for the runtime.
func settle(t *testing.T, m Model, cmd tea.Cmd) Model {
	t.Helper()
	queue := []tea.Cmd{cmd}
	for len(queue) > 0 {
		c := queue[0]
		queue = queue[1:]
		if c == nil {
			continue
		}
		done := make(chan tea.Msg, 1)
		go func() { done <- c() }()
		var msg tea.Msg
		select {
		case msg = <-done:
		case <-time.After(50 * time.Millisecond):
			continue // a timer; not interesting here
		}
		if batch, ok := msg.(tea.BatchMsg); ok {
			queue = append(queue, batch...)
			continue
		}
		switch msg.(type) {
		case ipResultMsg, infoResultMsg, providerResultMsg, checkResultMsg:
			next, c := m.Update(msg)
			m = next.(Model)
			queue = append(queue, c)
		}
	}
	return m
}

func sized(m Model, w, h int) Model {
	next, _ := m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	return next.(Model)
}

func plain(m Model) string { return ansi.Strip(m.render()) }

func press(m Model, code rune, text string) (Model, tea.Cmd) {
	next, cmd := m.Update(tea.KeyPressMsg{Code: code, Text: text})
	return next.(Model), cmd
}

func TestFirstFrameRendersBeforeAnyAnswer(t *testing.T) {
	m := sized(newTestModel(v4Only()), 120, 40)
	out := plain(m)
	for _, want := range []string{"? bounatsa: checking", "Network", "IPv4", "IPv6", "looking up", "Providers", "My checks"} {
		if !strings.Contains(out, want) {
			t.Errorf("first frame is missing %q\n%s", want, out)
		}
	}
}

func TestNetworkPanelFillsIn(t *testing.T) {
	m := newTestModel(v4Only())
	m = settle(t, sized(m, 120, 40), m.Init())
	out := plain(m)
	for _, want := range []string{
		"● bounatsa: all clear",
		"● 203.0.113.7",
		"○ no IPv6",
		"Example Net · AS64500",
		"Athens, Greece",
		"Recent",
		"Athens, GR",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q\n%s", want, out)
		}
	}
}

func TestOfflineHeaderAndInlineError(t *testing.T) {
	c := &fakeIP{
		v4Err: context.DeadlineExceeded,
		v6Err: fmt.Errorf("%w: no route", ip.ErrUnavailable),
	}
	m := newTestModel(c)
	m = settle(t, sized(m, 120, 40), m.Init())
	out := plain(m)
	for _, want := range []string{"○ bounatsa: offline", "○ timed out", "○ no IPv6"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q\n%s", want, out)
		}
	}
}

func TestIPChangeIsHighlightedAndRecorded(t *testing.T) {
	c := v4Only()
	m := newTestModel(c)
	m = settle(t, sized(m, 120, 40), m.Init())

	c.setV4("198.51.100.9") // the VPN comes up
	m, cmd := press(m, 'r', "r")
	m = settle(t, m, cmd)

	out := plain(m)
	if !strings.Contains(out, "198.51.100.9") || !strings.Contains(out, "changed, was 203.0.113.7") {
		t.Errorf("change not highlighted\n%s", out)
	}
	if len(m.net.history) != 2 || m.net.history[0].addr.String() != "198.51.100.9" {
		t.Errorf("history = %+v, want the new address first", m.net.history)
	}

	// Once the highlight has run its course the row is calm again.
	m.net.v4.changedAt = time.Now().Add(-2 * flashFor)
	if out := plain(m); strings.Contains(out, "changed, was") {
		t.Errorf("highlight did not expire\n%s", out)
	}
}

func TestRefreshKeepsLastAddressOnError(t *testing.T) {
	c := v4Only()
	m := newTestModel(c)
	m = settle(t, sized(m, 120, 40), m.Init())

	c.mu.Lock()
	c.v4Err = errors.New("icanhazip.com answered 503 Service Unavailable")
	c.mu.Unlock()
	m, cmd := press(m, 'r', "r")
	m = settle(t, m, cmd)

	if out := plain(m); !strings.Contains(out, "○ icanhazip.com answered 503") {
		t.Errorf("error not shown inline\n%s", out)
	}
	if got := m.net.v4.addr.String(); got != "203.0.113.7" {
		t.Errorf("last known address lost: %s", got)
	}
}

func TestTabCyclesFocus(t *testing.T) {
	m := sized(newTestModel(v4Only()), 120, 40)
	if m.focus != panelNetwork {
		t.Fatalf("initial focus = %v", m.focus)
	}
	m, _ = press(m, tea.KeyTab, "")
	m, _ = press(m, tea.KeyTab, "")
	if m.focus != panelChecks {
		t.Errorf("after two tabs focus = %v, want checks", m.focus)
	}
	m, _ = press(m, tea.KeyTab, "")
	if m.focus != panelNetwork {
		t.Errorf("focus did not wrap: %v", m.focus)
	}
	next, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift})
	if got := next.(Model).focus; got != panelChecks {
		t.Errorf("shift+tab focus = %v, want checks", got)
	}
}

func TestHelpOverlayTogglesAndSwallowsKeys(t *testing.T) {
	m := sized(newTestModel(v4Only()), 120, 40)
	m, _ = press(m, '?', "?")
	if out := plain(m); !strings.Contains(out, "Keyboard") || !strings.Contains(out, "refresh now") {
		t.Fatalf("help overlay not shown\n%s", out)
	}
	m, _ = press(m, tea.KeyTab, "")
	if m.focus != panelNetwork {
		t.Error("tab moved focus behind the help overlay")
	}
	m, _ = press(m, tea.KeyEscape, "")
	if strings.Contains(plain(m), "Keyboard") {
		t.Error("esc did not close the help overlay")
	}
}

// Every frame must be exactly the size of the terminal at any size, or the
// screen tears while resizing.
func TestEveryLayoutFitsTheTerminal(t *testing.T) {
	base := withChecks(&fakeChecker{})
	base.ipc = &fakeIP{v4: "203.0.113.7", v6: "2001:db8:85a3:8d3:1319:8a2e:370:7348", info: athens}
	base = settle(t, sized(base, 120, 40), base.Init())

	for w := 1; w <= 200; w += 3 {
		for h := 1; h <= 60; h += 2 {
			for _, help := range []bool{false, true} {
				m := sized(base, w, h)
				m.showHelp = help
				if !help && (w+h)%4 == 0 {
					m.confirm = &confirmDelete{name: "API"}
				}
				if !help && (w+h)%4 == 1 {
					m.form = newAddForm(m.styles, w)
				}
				lines := strings.Split(m.render(), "\n")
				if len(lines) != h {
					t.Fatalf("%dx%d help=%v: %d lines", w, h, help, len(lines))
				}
				for i, line := range lines {
					if got := lipgloss.Width(line); got > w {
						t.Fatalf("%dx%d help=%v: line %d is %d cells wide", w, h, help, i, got)
					}
				}
			}
		}
	}
}

func TestLayoutBreakpoints(t *testing.T) {
	tests := []struct {
		w, h int
		want layout
	}{
		{140, 40, layoutWide},
		{100, 24, layoutWide},
		{99, 40, layoutStacked},
		{80, 24, layoutStacked},
		{80, 20, layoutCompact},
		{40, 40, layoutCompact},
	}
	for _, tt := range tests {
		if got := sized(newTestModel(v4Only()), tt.w, tt.h).layout(); got != tt.want {
			t.Errorf("%dx%d: layout = %v, want %v", tt.w, tt.h, got, tt.want)
		}
	}
}

func TestFullIPv6AddressFitsInWideLayout(t *testing.T) {
	const long = "2001:db8:85a3:8d3:1319:8a2e:370:7348"
	c := &fakeIP{v4: "203.0.113.7", v6: long, info: athens}
	m := newTestModel(c)
	m = settle(t, sized(m, wideMinWidth, 30), m.Init())
	if !strings.Contains(plain(m), long) {
		t.Errorf("IPv6 address was cut at the narrowest wide layout\n%s", plain(m))
	}
}

func TestProvidersFillIn(t *testing.T) {
	m := sized(newTestModel(v4Only()), 120, 40)
	if out := plain(m); !strings.Contains(out, "GitHub") || !strings.Contains(out, "checking") {
		t.Errorf("providers are not listed while loading\n%s", out)
	}
	m = settle(t, m, m.Init())
	out := plain(m)
	for _, want := range []string{"● bounatsa: all clear", "● GitHub", "● Cloudflare", "All Systems Operational"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q\n%s", want, out)
		}
	}
}

func TestDegradedProviderChangesHeaderAndExplainsItself(t *testing.T) {
	pages := &fakePages{}
	pages.set(cloudflareURL, troubled())
	m := newTestModelWith(v4Only(), pages, config.Default())
	m = settle(t, sized(m, 120, 40), m.Init())
	out := plain(m)
	for _, want := range []string{
		"◐ bounatsa: Cloudflare degraded",
		"● GitHub",
		"◐ Cloudflare",
		"Partially Degraded Service · 1 incident",
		"Increased HTTP Response Times · identified · 2h ago",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q\n%s", want, out)
		}
	}
}

func TestProviderErrorIsInlineAndOthersCarryOn(t *testing.T) {
	pages := &fakePages{errs: map[string]error{githubURL: context.DeadlineExceeded}}
	cfg := config.Default()
	cfg.Providers = append(cfg.Providers, config.Provider{Name: "Pager", Type: "pagerduty", URL: "https://example.com"})
	m := newTestModelWith(v4Only(), pages, cfg)
	m = settle(t, sized(m, 120, 40), m.Init())
	out := plain(m)
	for _, want := range []string{"? GitHub", "timed out", "● Cloudflare", "? Pager", `unknown type "pagerduty"`, "? bounatsa: 2 unknown"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q\n%s", want, out)
		}
	}
}

func TestWatchedComponentsDecideTheLevel(t *testing.T) {
	pages := &fakePages{}
	pages.set(cloudflareURL, troubled())
	cfg := config.Default()
	cfg.Providers[1].Components = []string{"DNS", "Teleporter"}
	m := newTestModelWith(v4Only(), pages, cfg)
	m = settle(t, sized(m, 120, 40), m.Init())
	out := plain(m)
	for _, want := range []string{"● bounatsa: all clear", "● Cloudflare", `no component named "Teleporter"`} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q\n%s", want, out)
		}
	}
	if strings.Contains(out, "Increased HTTP Response Times") {
		t.Errorf("incident for an unwatched component is shown\n%s", out)
	}
}

func TestProviderRecoversOnRefresh(t *testing.T) {
	pages := &fakePages{}
	pages.set(cloudflareURL, troubled())
	m := newTestModelWith(v4Only(), pages, config.Default())
	m = settle(t, sized(m, 120, 40), m.Init())

	pages.set(cloudflareURL, statuspage.Summary{Level: Up, Description: "All Systems Operational"})
	m, cmd := press(m, 'r', "r")
	if !m.prov.items[1].loading {
		t.Error("refresh did not start a fetch")
	}
	m = settle(t, m, cmd)
	if out := plain(m); !strings.Contains(out, "● bounatsa: all clear") {
		t.Errorf("header did not calm down\n%s", out)
	}
}

// A timer left over from before a manual refresh must not start a second
// polling loop.
func TestStaleProviderTickIsIgnored(t *testing.T) {
	m := newTestModel(v4Only())
	m = settle(t, sized(m, 120, 40), m.Init())
	stale := providerTickMsg{idx: 0, gen: m.prov.items[0].gen}

	m, cmd := press(m, 'r', "r")
	m = settle(t, m, cmd)

	next, cmd := m.Update(stale)
	if next.(Model).prov.items[0].loading || cmd != nil {
		t.Error("a stale tick started a fetch")
	}
	next, _ = m.Update(providerTickMsg{idx: 0, gen: m.prov.items[0].gen})
	if !next.(Model).prov.items[0].loading {
		t.Error("the current tick did not start a fetch")
	}
}

func TestProviderSelectionMovesOnlyWhenFocused(t *testing.T) {
	m := newTestModel(v4Only())
	m = settle(t, sized(m, 120, 40), m.Init())

	m, _ = press(m, 'j', "j")
	if m.prov.cursor != 0 {
		t.Error("j moved the provider selection while the network panel had focus")
	}
	m, _ = press(m, tea.KeyTab, "")
	m, _ = press(m, 'j', "j")
	m, _ = press(m, tea.KeyDown, "")
	if m.prov.cursor != 1 {
		t.Errorf("cursor = %d, want it to stop at the last provider", m.prov.cursor)
	}
	if out := plain(m); !strings.Contains(out, "▎ ● Cloudflare") {
		t.Errorf("selection marker missing\n%s", out)
	}
	m, _ = press(m, 'k', "k")
	m, _ = press(m, tea.KeyUp, "")
	if m.prov.cursor != 0 {
		t.Errorf("cursor = %d, want it to stop at the first provider", m.prov.cursor)
	}
}

func TestSelectedProviderStaysVisibleWhenTheListScrolls(t *testing.T) {
	cfg := config.Default()
	cfg.Providers = nil
	for i := range 20 {
		cfg.Providers = append(cfg.Providers, config.Provider{
			Name: fmt.Sprintf("Service %02d", i), Type: "statuspage", URL: fmt.Sprintf("https://s%d.example.com", i),
		})
	}
	m := newTestModelWith(v4Only(), &fakePages{}, cfg)
	m = settle(t, sized(m, 120, 30), m.Init())
	m, _ = press(m, tea.KeyTab, "")
	for range 19 {
		m, _ = press(m, 'j', "j")
	}
	if out := plain(m); !strings.Contains(out, "▎ ● Service 19") {
		t.Errorf("selected provider scrolled out of view\n%s", out)
	}
}

func TestNoProvidersEmptyState(t *testing.T) {
	cfg := config.Default()
	cfg.Providers = nil
	m := sized(newTestModelWith(v4Only(), &fakePages{}, cfg), 120, 40)
	if out := plain(m); !strings.Contains(out, "No providers yet") {
		t.Errorf("empty state missing\n%s", out)
	}
}

func TestNoChecksEmptyState(t *testing.T) {
	m := sized(newTestModel(v4Only()), 120, 40)
	if out := plain(m); !strings.Contains(out, "No checks yet. Press a to add one.") {
		t.Errorf("empty state missing\n%s", out)
	}
}

func TestChecksFillIn(t *testing.T) {
	m := sized(withChecks(&fakeChecker{}), 120, 40)
	if out := plain(m); !strings.Contains(out, "Database") || !strings.Contains(out, "? bounatsa: checking") {
		t.Errorf("checks are not listed while loading\n%s", out)
	}

	m = settle(t, m, m.Init())
	out := plain(m)
	for _, want := range []string{
		"○ bounatsa: Database down",
		"● API", "http  200 · cert 62d", "42ms",
		"◐ Shop", "cert expires in 5d", "1.2s",
		"○ Database", "tcp   connection refused",
		"▄", "×", // sparklines: a latency bar and a failed run
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q\n%s", want, out)
		}
	}
}

func TestHeaderShowsWorstAcrossEverything(t *testing.T) {
	checker := &fakeChecker{}
	m := withChecks(checker)
	m = settle(t, sized(m, 120, 40), m.Init())

	// The database comes back: the certificate warning is now the worst.
	checker.set("db.example.com:5432", checks.Result{Level: Up, Latency: 3 * time.Millisecond})
	m, cmd := press(m, 'r', "r")
	m = settle(t, m, cmd)
	if out := plain(m); !strings.Contains(out, "◐ bounatsa: Shop degraded") {
		t.Errorf("header is not the worst status\n%s", out)
	}
	if got := len(m.checks.items[2].samples); got != 2 {
		t.Errorf("samples = %d, want the failure and the recovery", got)
	}
}

func TestSparkline(t *testing.T) {
	m := newTestModel(v4Only())
	ms := func(n int) sample { return sample{latency: time.Duration(n) * time.Millisecond, ok: true} }

	got := ansi.Strip(m.sparkline([]sample{ms(10), ms(80), {}, ms(40)}, 6))
	if want := "  ▁█×▄"; got != want {
		t.Errorf("sparkline = %q, want %q", got, want)
	}
	// More samples than cells: the newest win.
	got = ansi.Strip(m.sparkline([]sample{ms(999), ms(10), ms(10)}, 2))
	if want := "▄▄"; got != want {
		t.Errorf("sparkline = %q, want %q", got, want)
	}
	if got := ansi.Strip(m.sparkline(nil, 4)); got != "    " {
		t.Errorf("empty sparkline = %q", got)
	}
}

func TestDeleteCheckAsksFirst(t *testing.T) {
	checker := &fakeChecker{}
	m := withChecks(checker)
	m = settle(t, sized(m, 120, 40), m.Init())

	m, _ = press(m, 'd', "d")
	if m.confirm != nil {
		t.Fatal("d opened the delete prompt outside the checks panel")
	}

	m.focus = panelChecks
	m, _ = press(m, 'j', "j")
	m, _ = press(m, 'd', "d")
	if out := plain(m); !strings.Contains(out, "Delete check") || !strings.Contains(out, "Stop checking Shop") {
		t.Fatalf("no delete prompt\n%s", out)
	}

	m, _ = press(m, 'n', "n")
	if m.confirm != nil || len(m.checks.items) != 3 {
		t.Fatal("n did not keep the check")
	}
	if _, saved := checker.lastSaved(); saved {
		t.Error("config saved without a change")
	}

	m, _ = press(m, 'd', "d")
	m, _ = press(m, 'y', "y")
	if len(m.checks.items) != 2 || m.checks.items[1].cfg.Name != "Database" {
		t.Fatalf("checks after delete = %+v", m.checks.configs())
	}
	saved, ok := checker.lastSaved()
	if !ok || len(saved) != 2 || saved[0].Name != "API" || saved[1].Name != "Database" {
		t.Errorf("saved = %+v", saved)
	}
	if out := plain(m); !strings.Contains(out, "deleted Shop") || strings.Contains(out, "Stop checking") {
		t.Errorf("no confirmation in the footer, or the prompt is still open\n%s", out)
	}
}

func TestDeletingLastCheckKeepsSelectionValid(t *testing.T) {
	m := withChecks(&fakeChecker{})
	m = settle(t, sized(m, 120, 40), m.Init())
	m.focus = panelChecks
	for range 3 {
		m, _ = press(m, 'j', "j")
		m, _ = press(m, 'd', "d")
		m, _ = press(m, 'y', "y")
	}
	if len(m.checks.items) != 0 || m.checks.cursor != 0 {
		t.Fatalf("items = %d, cursor = %d", len(m.checks.items), m.checks.cursor)
	}
	m, _ = press(m, 'd', "d")
	if m.confirm != nil {
		t.Error("delete prompt opened with nothing to delete")
	}
	if out := plain(m); !strings.Contains(out, "No checks yet") {
		t.Errorf("empty state missing after deleting everything\n%s", out)
	}
}

func TestResultForDeletedCheckIsIgnored(t *testing.T) {
	m := withChecks(&fakeChecker{})
	m = settle(t, sized(m, 120, 40), m.Init())
	gone := m.checks.items[0]
	m.checks.remove(gone.id)

	next, cmd := m.Update(checkResultMsg{id: gone.id, gen: gone.gen, res: checks.Result{Level: Down}})
	m = next.(Model)
	if cmd != nil || len(m.checks.items) != 2 || m.checks.items[0].cfg.Name != "Shop" {
		t.Errorf("a late result disturbed the list: %+v", m.checks.configs())
	}
	if next, cmd := m.Update(checkTickMsg{id: gone.id, gen: gone.gen}); cmd != nil || next.(Model).checks.loading() {
		t.Error("a late timer restarted a deleted check")
	}
}

func TestSaveFailureIsReported(t *testing.T) {
	checker := &fakeChecker{saveErr: errors.New("permission denied")}
	m := withChecks(checker)
	m = settle(t, sized(m, 140, 40), m.Init())
	m.focus = panelChecks
	m, _ = press(m, 'd', "d")
	m, _ = press(m, 'y', "y")
	if out := plain(m); !strings.Contains(out, "deleted API, but not saved: permission denied") {
		t.Errorf("save failure not reported\n%s", out)
	}
}

func TestAddFormOpensAndEscCloses(t *testing.T) {
	m := sized(newTestModel(v4Only()), 120, 40)
	m, _ = press(m, 'a', "a")
	out := plain(m)
	for _, want := range []string{"New check", "Type", "HTTP(S)", "Target", "Every", "30s", "Timeout", "5s"} {
		if !strings.Contains(out, want) {
			t.Errorf("form is missing %q\n%s", want, out)
		}
	}
	// Letters go to the form, not to the dashboard's shortcuts.
	m, _ = press(m, 'q', "q")
	if m.form == nil {
		t.Fatal("q closed the form")
	}
	m, _ = press(m, tea.KeyEscape, "")
	if m.form != nil {
		t.Error("esc did not close the form")
	}
}

func TestFormValidation(t *testing.T) {
	if err := durationAtLeast(5 * time.Second)("1s"); err == nil {
		t.Error("1s accepted as an interval")
	}
	if err := durationAtLeast(5 * time.Second)("soon"); err == nil {
		t.Error("nonsense accepted as an interval")
	}
	if err := durationAtLeast(5 * time.Second)(" 30s "); err != nil {
		t.Errorf("30s rejected: %v", err)
	}
	if _, err := parseExpect(checks.HTTP, "abc"); err == nil {
		t.Error("abc accepted as a status")
	}
	if n, err := parseExpect(checks.HTTP, " 204 "); err != nil || n != 204 {
		t.Errorf("204: %d, %v", n, err)
	}
	if n, err := parseExpect(checks.TCP, "abc"); err != nil || n != 0 {
		t.Errorf("status must be ignored for tcp: %d, %v", n, err)
	}

	f := &addForm{vals: &formValues{kind: kindValue{v: checks.TCP}, target: " db.example.com:5432 ", interval: "1m", timeout: "2s"}}
	c, err := f.check()
	want := config.Check{Name: "db.example.com:5432", Type: "tcp", Target: "db.example.com:5432",
		Interval: config.Duration(time.Minute), Timeout: config.Duration(2 * time.Second)}
	if err != nil || c != want {
		t.Errorf("check = %+v, %v\nwant %+v", c, err, want)
	}
}

// The flows below run the real program loop through teatest.

func TestProgramAddCheckThroughForm(t *testing.T) {
	checker := &fakeChecker{}
	m := New(config.Default(), Options{
		IP: v4Only(), Adapter: (&fakePages{}).adapter, Check: checker.run, SaveChecks: checker.save, Dark: true,
	})
	tm := teatest.NewTestModel(t, m, teatest.WithInitialTermSize(120, 40))
	waitFor := func(texts ...string) {
		t.Helper()
		teatest.WaitFor(t, tm.Output(), func(out []byte) bool {
			for _, text := range texts {
				if !bytes.Contains(out, []byte(text)) {
					return false
				}
			}
			return true
		}, teatest.WithDuration(5*time.Second))
	}
	// Huh moves to the next field with a message of its own, so give it a
	// moment to land before typing into that field.
	enter := func() {
		tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
		time.Sleep(100 * time.Millisecond)
	}

	waitFor("No checks yet. Press a to add one.")
	tm.Type("a")
	waitFor("New check")

	enter() // type: HTTP(S)
	tm.Type("https://example.com/health")
	enter()
	tm.Type("Example")
	enter()
	tm.Type("200")
	enter()
	enter() // every: 30s
	enter() // timeout: 5s

	// The renderer only redraws cells that changed, so a space that was
	// already blank is skipped: match single words.
	waitFor("added", "42ms")
	tm.Type("q")
	final := tm.FinalModel(t, teatest.WithFinalTimeout(5*time.Second)).(Model)

	want := config.Check{Name: "Example", Type: "http", Target: "https://example.com/health", ExpectStatus: 200,
		Interval: config.Duration(30 * time.Second), Timeout: config.Duration(5 * time.Second)}
	if got := final.checks.configs(); len(got) != 1 || got[0] != want {
		t.Errorf("checks = %+v\nwant %+v", got, want)
	}
	if saved, ok := checker.lastSaved(); !ok || len(saved) != 1 || saved[0] != want {
		t.Errorf("saved = %+v", saved)
	}
	if final.focus != panelChecks || final.form != nil {
		t.Errorf("focus = %v, form open = %v", final.focus, final.form != nil)
	}
}

func TestProgramFormRejectsBadTarget(t *testing.T) {
	tm := teatest.NewTestModel(t, newTestModel(v4Only()), teatest.WithInitialTermSize(120, 40))
	wait := func(text string) {
		t.Helper()
		teatest.WaitFor(t, tm.Output(), func(out []byte) bool { return bytes.Contains(out, []byte(text)) },
			teatest.WithDuration(5*time.Second))
	}
	wait("all clear")
	tm.Type("a")
	wait("New check")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	time.Sleep(100 * time.Millisecond) // let the form move to the target field
	tm.Type("ftp://example.com")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	wait("URL must start with http:// or https://")

	tm.Send(tea.KeyPressMsg{Code: tea.KeyEscape})
	tm.Type("q")
	final := tm.FinalModel(t, teatest.WithFinalTimeout(5*time.Second)).(Model)
	if len(final.checks.items) != 0 {
		t.Errorf("a check with a bad target was added: %+v", final.checks.configs())
	}
}

func TestProgramShowsProviderIncident(t *testing.T) {
	pages := &fakePages{}
	pages.set(cloudflareURL, troubled())
	tm := teatest.NewTestModel(t, newTestModelWith(v4Only(), pages, config.Default()), teatest.WithInitialTermSize(120, 40))

	teatest.WaitFor(t, tm.Output(), func(out []byte) bool {
		return bytes.Contains(out, []byte("Cloudflare degraded")) &&
			bytes.Contains(out, []byte("Increased HTTP Response Times"))
	}, teatest.WithDuration(5*time.Second))

	tm.Type("q")
	tm.WaitFinished(t, teatest.WithFinalTimeout(5*time.Second))
}

func TestProgramShowsIdentityThenQuits(t *testing.T) {
	tm := teatest.NewTestModel(t, newTestModel(v4Only()), teatest.WithInitialTermSize(120, 40))

	teatest.WaitFor(t, tm.Output(), func(out []byte) bool {
		return bytes.Contains(out, []byte("all clear")) &&
			bytes.Contains(out, []byte("203.0.113.7")) &&
			bytes.Contains(out, []byte("no IPv6")) &&
			bytes.Contains(out, []byte("Athens, Greece"))
	}, teatest.WithDuration(5*time.Second))

	tm.Type("q")
	tm.WaitFinished(t, teatest.WithFinalTimeout(5*time.Second))
}

func TestProgramHelpOverlay(t *testing.T) {
	tm := teatest.NewTestModel(t, newTestModel(v4Only()), teatest.WithInitialTermSize(120, 40))

	teatest.WaitFor(t, tm.Output(), func(out []byte) bool {
		return bytes.Contains(out, []byte("all clear"))
	}, teatest.WithDuration(5*time.Second))

	tm.Type("?")
	teatest.WaitFor(t, tm.Output(), func(out []byte) bool {
		return bytes.Contains(out, []byte("Keyboard"))
	}, teatest.WithDuration(5*time.Second))

	tm.Type("q")
	final := tm.FinalModel(t, teatest.WithFinalTimeout(5*time.Second)).(Model)
	if !final.showHelp {
		t.Error("help was not open when the program quit")
	}
}

func TestProgramRefreshPicksUpNewIP(t *testing.T) {
	c := v4Only()
	tm := teatest.NewTestModel(t, newTestModel(c), teatest.WithInitialTermSize(120, 40))

	teatest.WaitFor(t, tm.Output(), func(out []byte) bool {
		return bytes.Contains(out, []byte("203.0.113.7"))
	}, teatest.WithDuration(5*time.Second))

	c.setV4("198.51.100.9")
	tm.Type("r")
	teatest.WaitFor(t, tm.Output(), func(out []byte) bool {
		return bytes.Contains(out, []byte("198.51.100.9")) && bytes.Contains(out, []byte("changed"))
	}, teatest.WithDuration(5*time.Second))

	tm.Type("q")
	tm.WaitFinished(t, teatest.WithFinalTimeout(5*time.Second))
}

// TestPrintFrames prints frames at a few sizes for eyeballing:
//
//	BOUNATSA_FRAMES=1 go test ./internal/ui -run TestPrintFrames -v
func TestPrintFrames(t *testing.T) {
	if os.Getenv("BOUNATSA_FRAMES") == "" {
		t.Skip("set BOUNATSA_FRAMES=1 to print frames")
	}
	c := &fakeIP{v4: "203.0.113.7", v6Err: fmt.Errorf("%w: no route", ip.ErrUnavailable), info: athens}
	pages := &fakePages{}
	pages.set(cloudflareURL, troubled())
	base := withChecks(&fakeChecker{})
	base.ipc = c
	base.prov = newProviders(base.cfg.Providers, pages.adapter)
	base.focus = panelChecks
	base.checks.cursor = 1
	loading := sized(base, 120, 30)
	fmt.Printf("\n--- loading 120x30 ---\n%s\n", loading.render())

	base = settle(t, sized(base, 120, 30), base.Init())
	c.setV4("198.51.100.9")
	base, cmd := press(base, 'r', "r")
	base = settle(t, base, cmd)

	for _, size := range [][2]int{{120, 30}, {80, 24}, {60, 30}, {40, 14}} {
		fmt.Printf("\n--- %dx%d ---\n%s\n", size[0], size[1], sized(base, size[0], size[1]).render())
	}
	help := sized(base, 120, 30)
	help.showHelp = true
	fmt.Printf("\n--- help 120x30 ---\n%s\n", help.render())

	form := sized(base, 120, 30)
	form.form = newAddForm(form.styles, 120)
	form.form.form.Init()
	fmt.Printf("\n--- form 120x30 ---\n%s\n", form.render())

	del := sized(base, 80, 24)
	del.confirm = &confirmDelete{name: "Shop"}
	fmt.Printf("\n--- delete 80x24 ---\n%s\n", del.render())

	for _, size := range [][2]int{{120, 30}, {60, 20}, {40, 14}} {
		det := sized(base, size[0], size[1])
		det.focus = panelProviders
		det.prov.cursor = 1
		det.openDetail()
		fmt.Printf("\n--- provider detail %dx%d ---\n%s\n", size[0], size[1], det.render())
		det.detail = nil
		det.focus = panelChecks
		det.openDetail()
		fmt.Printf("\n--- check detail %dx%d ---\n%s\n", size[0], size[1], det.render())
	}
	filt := sized(base, 120, 30)
	filt.filtering = true
	filt.setFilter("sh")
	fmt.Printf("\n--- filter 120x30 ---\n%s\n", filt.render())
}

func TestFilterNarrowsBothListsAndEscClears(t *testing.T) {
	m := withChecks(&fakeChecker{})
	m = settle(t, sized(m, 120, 30), m.Init())

	m, _ = press(m, '/', "/")
	for _, r := range "Sho" {
		m, _ = press(m, r, string(r))
	}
	out := plain(m)
	if !strings.Contains(out, "/ Sho") {
		t.Errorf("the prompt should show what was typed:\n%s", out)
	}
	// The header still names the worst check; the list does not show it.
	if !strings.Contains(out, "Shop") || strings.Contains(out, "tcp") {
		t.Errorf("only Shop should be listed:\n%s", out)
	}
	if !strings.Contains(out, `Nothing matches "sho"`) {
		t.Errorf("the providers panel should say nothing matches:\n%s", out)
	}

	// q is a letter while typing, not quit.
	m, cmd := press(m, 'q', "q")
	if cmd != nil || m.filter != "Shoq" {
		t.Fatalf("q should be typed into the filter, got %q", m.filter)
	}
	m, _ = press(m, tea.KeyBackspace, "")
	m, _ = press(m, tea.KeyEnter, "")
	if m.filtering || m.filter != "Sho" {
		t.Fatalf("enter should keep the filter: filtering=%v filter=%q", m.filtering, m.filter)
	}
	if out := plain(m); !strings.Contains(out, "filter: Sho") {
		t.Errorf("the footer should say a filter is on:\n%s", out)
	}

	// The selection is the one visible row, so that is what d deletes.
	m.focus = panelChecks
	m, _ = press(m, 'd', "d")
	if m.confirm == nil || m.confirm.name != "Shop" {
		t.Fatalf("d should ask about Shop, got %+v", m.confirm)
	}
	m, _ = press(m, 'n', "n")

	m, _ = press(m, tea.KeyEscape, "")
	if out := plain(m); m.filter != "" || !strings.Contains(out, "Database") || !strings.Contains(out, "GitHub") {
		t.Errorf("esc should clear the filter:\n%s", out)
	}
}

func TestStatusChangeHighlightsTheRow(t *testing.T) {
	checker := &fakeChecker{}
	m := withChecks(checker)
	m = settle(t, sized(m, 120, 30), m.Init())
	api := m.checks.items[0]
	if api.change.flashing(time.Now()) {
		t.Fatal("a first result is not a change")
	}

	checker.set("https://api.example.com", checks.Result{Level: Down, Err: syscall.ECONNREFUSED})
	m, cmd := press(m, 'r', "r")
	m = settle(t, m, cmd)
	api = m.checks.items[0]
	if !api.change.flashing(time.Now()) || api.change.from != Up {
		t.Fatalf("API went down and should be highlighted: %+v", api.change)
	}
	if shop := m.checks.items[1]; shop.change.flashing(time.Now()) {
		t.Error("Shop did not change and should not be highlighted")
	}
	if api.change.flashing(time.Now().Add(flashFor + time.Second)) {
		t.Error("the highlight should end")
	}
	// The highlight is reverse video, which a plain frame cannot show; the
	// styled frame must differ from one with the highlight over.
	later := m
	later.checks.items = append([]check(nil), m.checks.items...)
	later.checks.items[0].change.at = time.Now().Add(-time.Hour)
	if m.render() == later.render() {
		t.Error("the highlighted row should be drawn differently")
	}
}

func TestProviderChangeIsHighlighted(t *testing.T) {
	pages := &fakePages{}
	m := newTestModelWith(v4Only(), pages, config.Default())
	m = settle(t, sized(m, 120, 30), m.Init())
	pages.set(cloudflareURL, troubled())
	m, cmd := press(m, 'r', "r")
	m = settle(t, m, cmd)
	if p := m.prov.items[1]; !p.change.flashing(time.Now()) || p.change.from != Up {
		t.Fatalf("Cloudflare changed and should be highlighted: %+v", p.change)
	}
	if p := m.prov.items[0]; p.change.flashing(time.Now()) {
		t.Error("GitHub did not change")
	}
}

func TestProviderDetailShowsIncidentsAndComponents(t *testing.T) {
	pages := &fakePages{}
	sum := troubled()
	sum.Incidents[0].Updates = []statuspage.Update{
		{Status: "identified", Body: "A fix is being rolled out.", At: time.Now().Add(-time.Hour)},
	}
	pages.set(cloudflareURL, sum)
	m := newTestModelWith(v4Only(), pages, config.Default())
	m = settle(t, sized(m, 100, 40), m.Init())

	m, _ = press(m, tea.KeyTab, "")
	m, _ = press(m, 'j', "j")
	m, _ = press(m, tea.KeyEnter, "")
	if m.detail == nil {
		t.Fatal("enter should open the detail view")
	}
	out := plain(m)
	for _, want := range []string{
		"Cloudflare", "Partially Degraded Service", cloudflareURL,
		"Incidents (1)", "Increased HTTP Response Times", "A fix is being rolled out.",
		"Maintenance (1)", "ATH on Friday",
		"Components (2)", "CDN/Cache", "degraded performance", "esc back",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("detail view should contain %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "My checks") {
		t.Errorf("the detail view should replace the panels:\n%s", out)
	}
	if strings.Index(out, "CDN/Cache  degraded") > strings.Index(out, "DNS  ") {
		t.Errorf("affected components should come first:\n%s", out)
	}

	m, _ = press(m, tea.KeyEscape, "")
	if out := plain(m); m.detail != nil || !strings.Contains(out, "My checks") {
		t.Errorf("esc should go back to the dashboard:\n%s", out)
	}
}

func TestCheckDetailShowsTheResponse(t *testing.T) {
	checker := &fakeChecker{}
	m := withChecks(checker)
	checker.set("https://api.example.com", checks.Result{
		Level: Up, Latency: 42 * time.Millisecond, StatusCode: 200, Proto: "HTTP/2.0",
		RemoteAddr: "192.0.2.10:443", CertIssuer: "Example CA",
		CertExpiry: time.Now().Add(62*24*time.Hour + time.Hour),
	})
	m = settle(t, sized(m, 100, 40), m.Init())
	m.focus = panelChecks
	m, _ = press(m, tea.KeyEnter, "")
	out := plain(m)
	for _, want := range []string{
		"API", "● up", "https://api.example.com", "any 2xx status", "30s · timeout 5s",
		"200 · HTTP/2.0", "42ms", "192.0.2.10:443", "expires in 62 days", "Example CA", "min 42ms",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("detail view should contain %q:\n%s", want, out)
		}
	}

	// A check that is down gives its whole error, not the short form.
	m, _ = press(m, tea.KeyEscape, "")
	m, _ = press(m, 'j', "j")
	m, _ = press(m, 'j', "j")
	m, _ = press(m, tea.KeyEnter, "")
	if out := plain(m); !strings.Contains(out, "○ down") || !strings.Contains(out, "Error") {
		t.Errorf("a failing check should show its error:\n%s", out)
	}
}

func TestDetailScrollsAndStaysInBounds(t *testing.T) {
	pages := &fakePages{}
	sum := troubled()
	for i := range 60 {
		sum.Components = append(sum.Components, statuspage.Component{
			Name: fmt.Sprintf("Edge %02d", i), Level: Up, Status: "operational",
		})
	}
	pages.set(cloudflareURL, sum)
	m := newTestModelWith(v4Only(), pages, config.Default())
	m = settle(t, sized(m, 80, 24), m.Init())
	m.focus, m.prov.cursor = panelProviders, 1
	m, _ = press(m, tea.KeyEnter, "")

	if out := plain(m); !strings.Contains(out, "1–19 of") || strings.Contains(out, "Edge 59") {
		t.Errorf("the view should start at the top and say where it is:\n%s", out)
	}
	m, _ = press(m, 'k', "k")
	if m.detail.scroll != 0 {
		t.Errorf("scrolling up from the top should stay put, got %d", m.detail.scroll)
	}
	next, _ := m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelDown})
	m = next.(Model)
	if m.detail.scroll != 3 {
		t.Errorf("the wheel should scroll three lines, got %d", m.detail.scroll)
	}
	m, _ = press(m, 'G', "G")
	out := plain(m)
	if !strings.Contains(out, "Edge 59") {
		t.Errorf("G should go to the end:\n%s", out)
	}
	bottom := m.detail.scroll
	m, _ = press(m, 'j', "j")
	if m.detail.scroll != bottom {
		t.Errorf("scrolling past the end should stay put")
	}
	// A shorter window must not leave the view scrolled past its end.
	m = sized(m, 80, 60)
	for i, line := range strings.Split(m.render(), "\n") {
		if got := lipgloss.Width(line); got != 80 {
			t.Fatalf("line %d is %d cells wide, want 80", i, got)
		}
	}
}

func TestMouseWheelMovesTheSelection(t *testing.T) {
	m := withChecks(&fakeChecker{})
	m = settle(t, sized(m, 120, 30), m.Init())
	m.focus = panelChecks
	next, _ := m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelDown})
	m = next.(Model)
	if m.checks.cursor != 1 {
		t.Errorf("wheel down should move the selection, cursor=%d", m.checks.cursor)
	}
	next, _ = m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelUp})
	if m = next.(Model); m.checks.cursor != 0 {
		t.Errorf("wheel up should move it back, cursor=%d", m.checks.cursor)
	}
}

func TestDetailViewsFitEverySize(t *testing.T) {
	pages := &fakePages{}
	pages.set(cloudflareURL, troubled())
	base := withChecks(&fakeChecker{})
	base.prov = newProviders(base.cfg.Providers, pages.adapter)
	base = settle(t, sized(base, 120, 30), base.Init())
	for _, focus := range []panelID{panelNetwork, panelProviders, panelChecks} {
		for _, size := range [][2]int{{160, 50}, {100, 20}, {80, 24}, {44, 23}, {40, 14}, {24, 6}, {10, 3}} {
			m := sized(base, size[0], size[1])
			m.focus = focus
			m.openDetail()
			if m.detail == nil {
				t.Fatalf("panel %d: no detail view", focus)
			}
			lines := strings.Split(m.render(), "\n")
			if len(lines) != size[1] {
				t.Errorf("panel %d at %v: %d lines", focus, size, len(lines))
			}
			for i, line := range lines {
				if got := lipgloss.Width(line); got != size[0] {
					t.Errorf("panel %d at %v: line %d is %d cells wide", focus, size, i, got)
					break
				}
			}
		}
	}
}

// Text from a status page, an IP service or a failing check must not be
// able to send escape sequences to the terminal.
func TestRemoteTextCannotInjectEscapeSequences(t *testing.T) {
	const evil = "\x1b]0;pwned\x07\x1b]52;c;ZXZpbA==\x07\x1b[2J"
	body := `{"page":{"name":"x"},"status":{"indicator":"minor","description":"Degraded` + `\u001b]0;pwned\u0007"},
		"components":[{"id":"1","name":"CDN\u001b[2J","status":"degraded_performance"}],
		"incidents":[{"name":"Slow\u001b]52;c;ZXZpbA==\u0007","status":"identified","impact":"minor",
			"incident_updates":[{"status":"identified","body":"Fix\u001b[2J on the way\u009b31m"}]}],
		"scheduled_maintenances":[]}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, body)
	}))
	defer srv.Close()

	cfg := config.Default()
	cfg.Providers = []config.Provider{{Name: "Evil", Type: "statuspage", URL: srv.URL,
		Interval: config.Duration(time.Minute), Timeout: config.Duration(5 * time.Second)}}
	cfg.Checks = []config.Check{checkCfg("Check", "http", "https://check.example.com")}
	checker := &fakeChecker{}
	checker.set("https://check.example.com", checks.Result{Level: Down, Err: errors.New("server said " + evil)})
	c := v4Only()
	c.info = ip.Info{ISP: "Net", City: "Athens"}

	m := New(cfg, Options{
		IP: c, Check: checker.run, Dark: true,
		Adapter: func(kind string) (statuspage.Adapter, error) {
			return statuspage.NewAdapter(kind, srv.Client(), "test")
		},
	})
	m = settle(t, sized(m, 120, 40), m.Init())
	if m.prov.items[0].err != nil {
		t.Fatalf("the page should load: %v", m.prov.items[0].err)
	}

	frames := []string{m.render()}
	for _, focus := range []panelID{panelProviders, panelChecks} {
		d := m
		d.focus = focus
		d.openDetail()
		frames = append(frames, d.render())
	}
	for i, frame := range frames {
		if !strings.Contains(ansi.Strip(frame), "Slow") && i < 2 {
			t.Errorf("frame %d should show the incident", i)
		}
		for _, bad := range []string{"\x1b]", "\x07", "\x1b[2J", "\u009b"} {
			if strings.Contains(frame, bad) {
				t.Errorf("frame %d lets %q through to the terminal", i, bad)
			}
		}
	}
}
