package ui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/gobyte-software/bounatsa/internal/config"
	"github.com/gobyte-software/bounatsa/internal/errtext"
	"github.com/gobyte-software/bounatsa/internal/statuspage"
)

// AdapterFunc returns the status page adapter for a provider type.
type AdapterFunc func(kind string) (statuspage.Adapter, error)

const (
	maxProviderNameWidth = 18
	maxProviderExtras    = 3 // incident lines shown under one provider
)

// provider is one status page and what we last learned from it.
type provider struct {
	cfg     config.Provider
	adapter statuspage.Adapter

	loading bool // a refresh is in flight
	checked bool // the first fetch has finished (or could never start)
	sum     statuspage.Summary
	err     error
	missing []string // configured components the page does not have

	// gen counts fetches, so a timer left over from before a manual refresh
	// does not start a second polling loop.
	gen int

	checkedAt time.Time
	change    change
}

// inFlight is true from startup until the first answer, and during refreshes.
func (p provider) inFlight() bool { return p.loading || !p.checked }

func (p provider) level() Level {
	if !p.checked || p.err != nil {
		return Unknown
	}
	return p.sum.Level
}

type providers struct {
	items  []provider
	cursor int    // an index into items; always a visible one when any is
	filter string // lower case; empty shows everything
}

// visible returns the indexes of the providers the filter lets through.
func (ps providers) visible() []int {
	out := make([]int, 0, len(ps.items))
	for i, p := range ps.items {
		if matches(ps.filter, p.cfg.Name, p.cfg.URL) {
			out = append(out, i)
		}
	}
	return out
}

func (ps providers) selected() (int, bool) {
	if slices.Contains(ps.visible(), ps.cursor) {
		return ps.cursor, true
	}
	return 0, false
}

func (ps *providers) setFilter(f string) {
	ps.filter = f
	ps.move(0)
}

type providerResultMsg struct {
	idx, gen int
	sum      statuspage.Summary
	err      error
}

type providerTickMsg struct{ idx, gen int }

func newProviders(cfgs []config.Provider, adapters AdapterFunc) providers {
	var ps providers
	for _, c := range cfgs {
		p := provider{cfg: c}
		p.adapter, p.err = adapters(c.Type)
		p.checked = p.err != nil // nothing to wait for
		ps.items = append(ps.items, p)
	}
	return ps
}

func (p provider) fetch(idx int) tea.Cmd {
	gen, adapter, url, timeout := p.gen, p.adapter, p.cfg.URL, p.cfg.Timeout.D()
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		sum, err := adapter.Fetch(ctx, url)
		return providerResultMsg{idx: idx, gen: gen, sum: sum, err: err}
	}
}

// init fetches every provider. It does not mark them loading: until the
// first answer, "not checked yet" already says so.
func (ps providers) init() tea.Cmd {
	var cmds []tea.Cmd
	for i, p := range ps.items {
		if p.adapter != nil {
			cmds = append(cmds, p.fetch(i))
		}
	}
	return tea.Batch(cmds...)
}

// refresh fetches every provider that is not already being fetched.
func (ps *providers) refresh() tea.Cmd {
	var cmds []tea.Cmd
	for i := range ps.items {
		cmds = append(cmds, ps.start(i))
	}
	return tea.Batch(cmds...)
}

func (ps *providers) start(i int) tea.Cmd {
	p := &ps.items[i]
	if p.adapter == nil || p.inFlight() {
		return nil
	}
	p.loading = true
	p.gen++
	return p.fetch(i)
}

func (ps *providers) gotResult(msg providerResultMsg) tea.Cmd {
	if msg.idx >= len(ps.items) || msg.gen != ps.items[msg.idx].gen {
		return nil
	}
	p := &ps.items[msg.idx]
	was, first := p.level(), !p.checked
	p.loading, p.checked, p.err = false, true, msg.err
	if msg.err == nil {
		p.sum, p.missing = msg.sum.Watch(p.cfg.Components)
	}
	p.checkedAt = time.Now()
	tick := providerTickMsg{idx: msg.idx, gen: p.gen}
	return tea.Batch(
		p.change.note(first, was, p.level(), p.checkedAt),
		tea.Tick(p.cfg.Interval.D(), func(time.Time) tea.Msg { return tick }),
	)
}

func (ps *providers) gotTick(msg providerTickMsg) tea.Cmd {
	if msg.idx >= len(ps.items) || msg.gen != ps.items[msg.idx].gen {
		return nil
	}
	return ps.start(msg.idx)
}

// pending reports whether any provider is still waiting for its first answer.
func (ps providers) pending() bool {
	for _, p := range ps.items {
		if !p.checked {
			return true
		}
	}
	return false
}

func (ps providers) loading() bool {
	for _, p := range ps.items {
		if p.loading {
			return true
		}
	}
	return false
}

func (ps *providers) move(delta int) {
	ps.cursor = moveWithin(ps.visible(), ps.cursor, delta)
}

// extras are the lines under a provider that say what is wrong: open
// incidents first, then maintenance in progress, then affected components.
func (p provider) extras(now time.Time) []string {
	if !p.checked || p.err != nil {
		return nil
	}
	var out []string
	for _, name := range p.missing {
		out = append(out, fmt.Sprintf("no component named %q on this page", name))
	}
	for _, inc := range p.sum.Incidents {
		out = append(out, joinDot(inc.Name, inc.Status, ago(now, inc.StartedAt)))
	}
	for _, mt := range p.sum.Maintenances {
		if mt.InProgress(now) {
			out = append(out, joinDot(mt.Name, "maintenance in progress"))
		}
	}
	if len(p.sum.Incidents) == 0 {
		if affected := p.sum.Affected(); len(affected) > 0 {
			const show = 3
			names := make([]string, 0, show)
			for _, c := range affected[:min(show, len(affected))] {
				names = append(names, c.Name+" ("+c.Status+")")
			}
			line := strings.Join(names, ", ")
			if more := len(affected) - show; more > 0 {
				line += fmt.Sprintf(" +%d more", more)
			}
			out = append(out, line)
		}
	}
	return out
}

// providerLines renders the provider list into h lines of w cells. When
// there is room to spare, troubled providers explain themselves underneath.
func (m Model) providerLines(w, h int, showCursor bool) []string {
	s, ps := m.styles, m.prov
	now := time.Now()

	vis := ps.visible()
	if len(vis) == 0 {
		return fit([]string{s.muted.Render(noMatch(ps.filter))}, w, h)
	}
	nameW := 0
	for _, p := range ps.items {
		nameW = max(nameW, lipgloss.Width(p.cfg.Name))
	}
	nameW = max(min(nameW, maxProviderNameWidth, w/3), 1)
	const lead = 4                      // cursor and symbol columns
	indent := strings.Repeat(" ", lead) // explanations sit under the name

	spare := h - len(vis)
	blocks := make([][]string, len(vis))
	cursorAt := 0
	for bi, i := range vis {
		p := ps.items[i]
		selected := showCursor && i == ps.cursor
		if i == ps.cursor {
			cursorAt = bi
		}

		cursor := "  "
		if selected {
			cursor = s.accent.Render("▎ ")
		}
		level := p.level()
		symbol := s.level(level).Render(level.Symbol())
		name := padRight(truncate(p.cfg.Name, nameW), nameW)
		switch {
		case p.change.flashing(now):
			name = s.flashFor(level).Render(name)
		case selected:
			name = s.strong.Render(name)
		}

		var desc string
		switch {
		case !p.checked:
			symbol, desc = m.spin.View(), s.muted.Render("checking")
		case p.err != nil:
			desc = s.down.Render(errtext.Short(p.err))
		case level == Up:
			desc = s.muted.Render(p.sum.Description)
		default:
			desc = s.level(level).Render(p.sum.Description)
			if n := count(len(p.sum.Incidents), "incident"); n != "" {
				desc += s.muted.Render(" · " + n)
			}
		}
		block := []string{cursor + symbol + " " + name + "  " + desc}

		extras := p.extras(now)
		take := min(len(extras), maxProviderExtras, max(spare, 0))
		spare -= take
		for j, line := range extras[:take] {
			if j == take-1 && len(extras) > take {
				line = truncate(line, w-len(indent)-10) + fmt.Sprintf(" (+%d more)", len(extras)-take)
			}
			block = append(block, indent+s.muted.Render(line))
		}
		blocks[bi] = block
	}

	// Scroll by whole providers so the selected one is always in view.
	first := 0
	for showCursor {
		used := 0
		for _, b := range blocks[first : cursorAt+1] {
			used += len(b)
		}
		if used <= h || first >= cursorAt {
			break
		}
		first++
	}
	var lines []string
	for _, b := range blocks[first:] {
		lines = append(lines, b...)
	}
	return fit(lines, w, h)
}

// extraLines is how many explanation lines the panel would like to show.
func (ps providers) extraLines(now time.Time) int {
	n := 0
	for _, i := range ps.visible() {
		n += min(len(ps.items[i].extras(now)), maxProviderExtras)
	}
	return n
}

// count returns "1 incident", "3 incidents", or "" for none.
func count(n int, noun string) string {
	switch n {
	case 0:
		return ""
	case 1:
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// ago describes how long before now t was, e.g. "14m ago".
func ago(now, t time.Time) string {
	if t.IsZero() {
		return ""
	}
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	}
	return fmt.Sprintf("%dd ago", int(d.Hours()/24))
}

func joinDot(parts ...string) string {
	kept := parts[:0:0]
	for _, p := range parts {
		if p != "" {
			kept = append(kept, p)
		}
	}
	return strings.Join(kept, " · ")
}
