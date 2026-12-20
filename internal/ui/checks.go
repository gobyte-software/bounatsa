package ui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/gobyte-software/bounatsa/internal/checks"
	"github.com/gobyte-software/bounatsa/internal/config"
	"github.com/gobyte-software/bounatsa/internal/errtext"
)

// CheckFunc runs one check. The context carries the check's timeout.
type CheckFunc func(ctx context.Context, c config.Check) checks.Result

const (
	maxSamples        = 60 // latency history kept per check
	maxCheckNameWidth = 20
	maxSparkWidth     = 24
	minSparkWidth     = 6
	minDetailWidth    = 14
	wantDetailWidth   = 20 // the most the words may keep from the sparkline
	latencyWidth      = 5
)

// sample is one run in a check's history.
type sample struct {
	latency time.Duration
	ok      bool
}

// check is one of the user's checks and what we last learned from it.
type check struct {
	id  int // stable while the list changes around it
	cfg config.Check

	loading bool // a re-run is in flight
	checked bool // the first run has finished
	res     checks.Result
	samples []sample // oldest first

	// gen counts runs, so a timer left over from before a manual refresh
	// does not start a second polling loop.
	gen int

	change change
}

func (c check) inFlight() bool { return c.loading || !c.checked }

func (c check) level() Level {
	if !c.checked {
		return Unknown
	}
	return c.res.Level
}

type checkList struct {
	items  []check
	cursor int    // an index into items; always a visible one when any is
	filter string // lower case; empty shows everything
	nextID int
}

// visible returns the indexes of the checks the filter lets through.
func (cl checkList) visible() []int {
	out := make([]int, 0, len(cl.items))
	for i, c := range cl.items {
		if matches(cl.filter, c.cfg.Name, c.cfg.Type, c.cfg.Target) {
			out = append(out, i)
		}
	}
	return out
}

func (cl *checkList) setFilter(f string) {
	cl.filter = f
	cl.move(0)
}

type checkResultMsg struct {
	id, gen int
	res     checks.Result
}

type checkTickMsg struct{ id, gen int }

func newCheckList(cfgs []config.Check) checkList {
	var cl checkList
	for _, c := range cfgs {
		cl.items = append(cl.items, check{id: cl.nextID, cfg: c})
		cl.nextID++
	}
	return cl
}

func (c check) run(run CheckFunc) tea.Cmd {
	id, gen, cfg := c.id, c.gen, c.cfg
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), cfg.Timeout.D())
		defer cancel()
		return checkResultMsg{id: id, gen: gen, res: run(ctx, cfg)}
	}
}

func (cl *checkList) find(id int) *check {
	for i := range cl.items {
		if cl.items[i].id == id {
			return &cl.items[i]
		}
	}
	return nil
}

// init runs every check. Until its first result, "not checked yet" already
// says a check is in flight.
func (cl checkList) init(run CheckFunc) tea.Cmd {
	var cmds []tea.Cmd
	for _, c := range cl.items {
		cmds = append(cmds, c.run(run))
	}
	return tea.Batch(cmds...)
}

// refresh re-runs every check that is not already running.
func (cl *checkList) refresh(run CheckFunc) tea.Cmd {
	var cmds []tea.Cmd
	for i := range cl.items {
		cmds = append(cmds, cl.start(&cl.items[i], run))
	}
	return tea.Batch(cmds...)
}

func (cl *checkList) start(c *check, run CheckFunc) tea.Cmd {
	if c.inFlight() {
		return nil
	}
	c.loading = true
	c.gen++
	return c.run(run)
}

func (cl *checkList) gotResult(msg checkResultMsg) tea.Cmd {
	c := cl.find(msg.id)
	if c == nil || msg.gen != c.gen {
		return nil // deleted, or superseded
	}
	was, first := c.level(), !c.checked
	c.loading, c.checked, c.res = false, true, msg.res
	if c.res.At.IsZero() {
		c.res.At = time.Now()
	}
	c.samples = append(c.samples, sample{latency: msg.res.Latency, ok: msg.res.Level != Down})
	if len(c.samples) > maxSamples {
		c.samples = c.samples[len(c.samples)-maxSamples:]
	}
	tick := checkTickMsg{id: c.id, gen: c.gen}
	return tea.Batch(
		c.change.note(first, was, c.level(), c.res.At),
		tea.Tick(c.cfg.Interval.D(), func(time.Time) tea.Msg { return tick }),
	)
}

func (cl *checkList) gotTick(msg checkTickMsg, run CheckFunc) tea.Cmd {
	c := cl.find(msg.id)
	if c == nil || msg.gen != c.gen {
		return nil
	}
	return cl.start(c, run)
}

// add appends a check, selects it and starts its first run.
func (cl *checkList) add(cfg config.Check, run CheckFunc) tea.Cmd {
	c := check{id: cl.nextID, cfg: cfg}
	cl.nextID++
	cl.items = append(cl.items, c)
	cl.cursor = len(cl.items) - 1
	return c.run(run)
}

func (cl *checkList) remove(id int) {
	for i, c := range cl.items {
		if c.id == id {
			cl.items = append(cl.items[:i:i], cl.items[i+1:]...)
			break
		}
	}
	cl.move(0)
}

func (cl checkList) selected() (check, bool) {
	if !slices.Contains(cl.visible(), cl.cursor) {
		return check{}, false
	}
	return cl.items[cl.cursor], true
}

func (cl checkList) configs() []config.Check {
	out := make([]config.Check, 0, len(cl.items))
	for _, c := range cl.items {
		out = append(out, c.cfg)
	}
	return out
}

// pending reports whether any check is still waiting for its first result.
func (cl checkList) pending() bool {
	for _, c := range cl.items {
		if !c.checked {
			return true
		}
	}
	return false
}

func (cl checkList) loading() bool {
	for _, c := range cl.items {
		if c.loading {
			return true
		}
	}
	return false
}

func (cl *checkList) move(delta int) {
	cl.cursor = moveWithin(cl.visible(), cl.cursor, delta)
}

// detail is the few words after a check's name: what it found, or what
// went wrong.
func (m Model) checkDetail(c check, now time.Time) string {
	s := m.styles
	res := c.res
	switch {
	case !c.checked:
		return s.muted.Render("checking")
	case res.Level == Down:
		return s.down.Render(errtext.Short(res.Err))
	case res.Level == Degraded:
		if days, ok := res.CertDaysLeft(now); ok && days < checks.DefaultCertWarnDays {
			return s.degraded.Render(fmt.Sprintf("cert expires in %dd", days))
		}
		return s.degraded.Render(res.Warning)
	}
	switch c.cfg.Type {
	case checks.HTTP:
		text := fmt.Sprint(res.StatusCode)
		if days, ok := res.CertDaysLeft(now); ok {
			text += fmt.Sprintf(" · cert %dd", days)
		}
		return s.muted.Render(text)
	case checks.DNS:
		text := ""
		if len(res.Addrs) > 0 {
			text = res.Addrs[0]
		}
		if more := len(res.Addrs) - 1; more > 0 {
			text += fmt.Sprintf(" +%d", more)
		}
		return s.muted.Render(text)
	}
	return s.muted.Render("connected")
}

// checkLines renders the check list into h lines of w cells. Columns give
// way as the panel narrows: first the sparkline, then the type.
func (m Model) checkLines(w, h int, showCursor bool) []string {
	s, cl := m.styles, m.checks
	now := time.Now()

	nameW := 0
	for _, c := range cl.items {
		nameW = max(nameW, lipgloss.Width(c.cfg.Name))
	}
	nameW = max(min(nameW, maxCheckNameWidth, w/3), 1)

	const lead, kindW, gap = 4, 4, 2
	fixed := lead + nameW + gap + latencyWidth
	showKind := w-fixed-(gap+kindW) >= minDetailWidth+gap
	if showKind {
		fixed += gap + kindW
	}
	// The words come first; the sparkline takes what they can spare.
	wantDetail := minDetailWidth
	for _, c := range cl.items {
		wantDetail = max(wantDetail, lipgloss.Width(m.checkDetail(c, now)))
	}
	sparkW := min(w-fixed-gap-min(wantDetail, wantDetailWidth)-gap, maxSparkWidth)
	if sparkW < minSparkWidth {
		sparkW = 0
	} else {
		fixed += gap + sparkW
	}
	detailW := max(w-fixed-gap, 0)

	vis := cl.visible()
	if len(vis) == 0 {
		return fit([]string{s.muted.Render(noMatch(cl.filter))}, w, h)
	}
	// Keep the selection in view.
	first := 0
	if at := slices.Index(vis, cl.cursor); showCursor && at >= h {
		first = at - h + 1
	}

	lines := make([]string, 0, h)
	for _, i := range vis[first:] {
		if len(lines) == h {
			break
		}
		c := cl.items[i]
		selected := showCursor && i == cl.cursor

		cursor := "  "
		if selected {
			cursor = s.accent.Render("▎ ")
		}
		level := c.level()
		symbol := s.level(level).Render(level.Symbol())
		if !c.checked {
			symbol = m.spin.View()
		}
		name := padRight(truncate(c.cfg.Name, nameW), nameW)
		switch {
		case c.change.flashing(now):
			name = s.flashFor(level).Render(name)
		case selected:
			name = s.strong.Render(name)
		}

		var b strings.Builder
		b.WriteString(cursor + symbol + " " + name)
		if showKind {
			b.WriteString(strings.Repeat(" ", gap) + s.muted.Render(padRight(c.cfg.Type, kindW)))
		}
		b.WriteString(strings.Repeat(" ", gap) + padRight(truncate(m.checkDetail(c, now), detailW), detailW))
		b.WriteString(strings.Repeat(" ", gap) + s.muted.Render(padLeft(formatLatency(c), latencyWidth)))
		if sparkW > 0 {
			b.WriteString(strings.Repeat(" ", gap) + m.sparkline(c.samples, sparkW))
		}
		lines = append(lines, b.String())
	}
	return fit(lines, w, h)
}

var sparkBlocks = []rune("▁▂▃▄▅▆▇█")

// sparkline draws the most recent samples, newest on the right. The scale
// tops out at the slowest run or twice the typical one, whichever is more:
// steady latency is a level line at half height, and a spike stands above
// it. A failed run is a cross, so it shows without color.
func (m Model) sparkline(samples []sample, w int) string {
	if len(samples) > w {
		samples = samples[len(samples)-w:]
	}
	var good []time.Duration
	for _, sm := range samples {
		if sm.ok {
			good = append(good, sm.latency)
		}
	}
	var peak time.Duration
	if len(good) > 0 {
		slices.Sort(good)
		peak = max(good[len(good)-1], 2*good[len(good)/2])
	}

	var b strings.Builder
	b.WriteString(strings.Repeat(" ", w-len(samples)))
	for _, sm := range samples {
		if !sm.ok {
			b.WriteString(m.styles.down.Render("×"))
			continue
		}
		idx := 0
		if peak > 0 {
			idx = int(float64(sm.latency) / float64(peak) * float64(len(sparkBlocks)-1))
		}
		b.WriteString(m.styles.accent.Render(string(sparkBlocks[min(max(idx, 0), len(sparkBlocks)-1)])))
	}
	return b.String()
}

// formatLatency is the last run's latency, or empty when there is none.
func formatLatency(c check) string {
	if !c.checked {
		return ""
	}
	return formatMillis(c.res.Latency)
}

func formatMillis(d time.Duration) string {
	switch {
	case d <= 0:
		return ""
	case d < time.Millisecond:
		return "<1ms"
	case d < time.Second:
		return fmt.Sprintf("%dms", d.Milliseconds())
	case d < 10*time.Second:
		return fmt.Sprintf("%.1fs", d.Seconds())
	}
	return fmt.Sprintf("%.0fs", d.Seconds())
}

func padLeft(s string, w int) string {
	return strings.Repeat(" ", max(w-lipgloss.Width(s), 0)) + s
}
