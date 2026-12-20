package ui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/gobyte-software/bounatsa/internal/checks"
	"github.com/gobyte-software/bounatsa/internal/errtext"
	"github.com/gobyte-software/bounatsa/internal/statuspage"
)

// detailView is the full-height view of one row, opened with enter. It
// holds only what is being looked at: the content is drawn from live state,
// so it keeps up with refreshes while it is open.
type detailView struct {
	panel  panelID
	idx    int // the provider's index
	id     int // the check's id
	scroll int
}

// openDetail opens the detail view for the selection in the focused panel.
func (m *Model) openDetail() {
	switch m.focus {
	case panelNetwork:
		m.detail = &detailView{panel: panelNetwork}
	case panelProviders:
		if i, ok := m.prov.selected(); ok {
			m.detail = &detailView{panel: panelProviders, idx: i}
		}
	case panelChecks:
		if c, ok := m.checks.selected(); ok {
			m.detail = &detailView{panel: panelChecks, id: c.id}
		}
	}
}

func (m Model) detailKey(msg tea.KeyPressMsg) (Model, tea.Cmd) {
	page := max(m.detailPage()-1, 1)
	switch {
	case key.Matches(msg, m.keys.Quit):
		return m, tea.Quit
	case key.Matches(msg, m.keys.Close, m.keys.Open):
		m.detail = nil
	case key.Matches(msg, m.keys.Help):
		m.showHelp = true
	case key.Matches(msg, m.keys.Refresh):
		return m, m.refresh()
	case key.Matches(msg, m.keys.Up):
		m.scrollDetail(-1)
	case key.Matches(msg, m.keys.Down):
		m.scrollDetail(1)
	case key.Matches(msg, m.keys.PageUp):
		m.scrollDetail(-page)
	case key.Matches(msg, m.keys.PageDown):
		m.scrollDetail(page)
	case key.Matches(msg, m.keys.Top):
		m.scrollDetail(-1 << 30)
	case key.Matches(msg, m.keys.Bottom):
		m.scrollDetail(1 << 30)
	}
	return m, nil
}

const (
	detailPadX     = 3  // the frame's border and padding on one side
	detailMaxWidth = 96 // longer lines of prose are hard to read
)

// detailSize is the size of the frame the detail view is drawn in.
func (m Model) detailSize() (w, h int) { return m.width - 2, max(m.height-3, 0) }

// detailPage is how many lines of the detail view are on screen at once.
func (m Model) detailPage() int {
	w, h := m.detailSize()
	_, lines := m.detailContent(w - 2*detailPadX)
	if h-4 >= len(lines) {
		return max(h-4, 1) // it all fits, with air
	}
	return max(h-2, 1)
}

func (m *Model) scrollDetail(delta int) {
	if m.detail == nil {
		return
	}
	w, _ := m.detailSize()
	_, lines := m.detailContent(w - 2*detailPadX)
	top := max(len(lines)-m.detailPage(), 0)
	// A copy, because the model is passed around by value.
	d := *m.detail
	d.scroll = min(max(min(d.scroll, top)+delta, 0), top)
	m.detail = &d
}

// detailBody draws the detail view into w by h cells.
func (m Model) detailBody(w, h int) []string {
	title, lines := m.detailContent(w - 2*detailPadX)
	page := m.detailPage()
	top := max(len(lines)-page, 0)
	scroll := min(m.detail.scroll, top)

	var foot string
	if top > 0 {
		foot = fmt.Sprintf("%d–%d of %d", scroll+1, scroll+page, len(lines))
	}
	return m.frame(true, title, foot, w, h, len(lines), func(_, h int) []string {
		return lines[scroll:min(scroll+h, len(lines))]
	})
}

// detailContent is the title and every line of the open detail view, at
// most w cells wide.
func (m Model) detailContent(w int) (string, []string) {
	w = min(max(w, 1), detailMaxWidth)
	switch d := m.detail; d.panel {
	case panelProviders:
		if d.idx < len(m.prov.items) {
			p := m.prov.items[d.idx]
			return p.cfg.Name, m.providerDetail(p, w)
		}
	case panelChecks:
		if c := m.checks.find(d.id); c != nil {
			return c.cfg.Name, m.checkDetailLines(*c, w)
		}
	case panelNetwork:
		rows := 5
		if n := len(m.net.history); n > 0 {
			rows += 2 + n
		}
		return "Network", m.networkLines(w, rows)
	}
	return "Gone", []string{m.styles.muted.Render("This is no longer here. Press esc to go back.")}
}

const detailLabelWidth = 11

// field is one "label  value" row. Long values wrap under themselves.
func (m Model) field(w int, label, value string) []string {
	if value == "" {
		return nil
	}
	head := m.styles.muted.Render(padRight(label, detailLabelWidth))
	indent := strings.Repeat(" ", detailLabelWidth)
	var out []string
	for i, line := range wrap(value, w-detailLabelWidth) {
		if i == 0 {
			out = append(out, head+line)
		} else {
			out = append(out, indent+line)
		}
	}
	return out
}

// since says when a row took its current status.
func since(c change, level Level, now time.Time) string {
	if c.at.IsZero() {
		return ""
	}
	return fmt.Sprintf("%s since %s, was %s", level, clock(c.at, now), c.from)
}

// providerDetail is everything a status page told us: incidents with their
// updates, maintenance, and every component.
func (m Model) providerDetail(p provider, w int) []string {
	s := m.styles
	now := time.Now()
	level := p.level()

	var lines []string
	add := func(more ...string) { lines = append(lines, more...) }
	heading := func(text string) { add("", s.strong.Render(text)) }

	switch {
	case !p.checked:
		add(m.spin.View() + s.muted.Render(" checking"))
	case p.err != nil:
		add(s.level(level).Render(level.Symbol() + " " + errtext.Short(p.err)))
	default:
		add(s.level(level).Bold(true).Render(level.Symbol() + " " + p.sum.Description))
	}
	add("")
	add(m.field(w, "Page", p.cfg.URL)...)
	if !p.checkedAt.IsZero() {
		add(m.field(w, "Checked", clock(p.checkedAt, now)+" · every "+short(p.cfg.Interval.D()))...)
	}
	add(m.field(w, "Status", since(p.change, level, now))...)
	add(m.field(w, "Watching", strings.Join(p.cfg.Components, ", "))...)
	if p.err != nil {
		add(m.field(w, "Error", errtext.Full(p.err))...)
	}
	for _, name := range p.missing {
		add(s.degraded.Render(truncate(fmt.Sprintf("No component named %q on this page.", name), w)))
	}
	if !p.checked || (p.err != nil && p.sum.Description == "") {
		return lines
	}
	if p.err != nil {
		add("", s.muted.Render("Below is the last answer the page gave."))
	}

	heading(titled("Incidents", len(p.sum.Incidents)))
	if len(p.sum.Incidents) == 0 {
		add(s.muted.Render("No open incidents."))
	}
	for i, inc := range p.sum.Incidents {
		if i > 0 {
			add("")
		}
		for j, line := range wrap(inc.Name, w-2) {
			lead := "  "
			if j == 0 {
				lead = s.level(inc.Level).Render(inc.Level.Symbol()) + " "
			}
			add(lead + line)
		}
		started := ""
		if !inc.StartedAt.IsZero() {
			started = "started " + ago(now, inc.StartedAt)
		}
		add(m.indented(w, s.muted, joinDot(inc.Status, started, strings.Join(inc.Components, ", ")))...)
		add(m.updates(w, inc.Updates, now)...)
		add(m.indented(w, s.muted, inc.URL)...)
	}

	if len(p.sum.Maintenances) > 0 {
		heading(titled("Maintenance", len(p.sum.Maintenances)))
	}
	for i, mt := range p.sum.Maintenances {
		if i > 0 {
			add("")
		}
		add(m.indented(w, lipgloss.NewStyle(), mt.Name)...)
		add(m.indented(w, s.muted, joinDot(mt.Status, window(mt, now), strings.Join(mt.Components, ", ")))...)
		add(m.updates(w, mt.Updates[:min(len(mt.Updates), 1)], now)...)
	}

	var comps []statuspage.Component
	for _, c := range p.sum.Components {
		if !c.IsGroup {
			comps = append(comps, c)
		}
	}
	if len(comps) > 0 {
		// Trouble first; otherwise the page's own order.
		slices.SortStableFunc(comps, func(a, b statuspage.Component) int {
			return boolRank(a.Level == Up) - boolRank(b.Level == Up)
		})
		heading(titled("Components", len(comps)))
		nameW := 0
		for _, c := range comps {
			nameW = max(nameW, lipgloss.Width(c.Name))
		}
		nameW = min(nameW, max(w/2, 8))
		for _, c := range comps {
			state := s.muted.Render(c.Status)
			if c.Level != Up {
				state = s.level(c.Level).Render(c.Status)
			}
			row := s.level(c.Level).Render(c.Level.Symbol()) + " " +
				padRight(truncate(c.Name, nameW), nameW) + "  " + state
			if c.Group != "" {
				row += s.muted.Render(" · " + c.Group)
			}
			add(truncate(row, w))
		}
	}
	return lines
}

// updates renders what was posted to an incident, newest first.
func (m Model) updates(w int, ups []statuspage.Update, now time.Time) []string {
	s := m.styles
	var out []string
	for _, u := range ups {
		out = append(out, "")
		out = append(out, "  "+truncate(s.muted.Render(clock(u.At, now))+"  "+u.Status, w-2))
		out = append(out, m.indented(w, lipgloss.NewStyle(), strings.Join(strings.Fields(u.Body), " "))...)
	}
	return out
}

// indented wraps text two cells in from the left.
func (m Model) indented(w int, style lipgloss.Style, text string) []string {
	if text == "" {
		return nil
	}
	var out []string
	for _, line := range wrap(text, w-2) {
		out = append(out, "  "+style.Render(line))
	}
	return out
}

// checkDetailLines is everything the last run of a check found, and how
// its latency has been.
func (m Model) checkDetailLines(c check, w int) []string {
	s := m.styles
	now := time.Now()
	level, res := c.level(), c.res

	var lines []string
	add := func(more ...string) { lines = append(lines, more...) }

	if !c.checked {
		add(m.spin.View() + s.muted.Render(" checking"))
	} else {
		add(truncate(s.level(level).Bold(true).Render(level.Symbol()+" "+level.String())+
			s.muted.Render(" · ")+m.checkDetail(c, now), w))
	}
	add("")
	add(m.field(w, "Type", c.cfg.Type)...)
	add(m.field(w, "Target", c.cfg.Target)...)
	if c.cfg.Type == checks.HTTP {
		expect := "any 2xx status"
		if c.cfg.ExpectStatus != 0 {
			expect = fmt.Sprintf("status %d", c.cfg.ExpectStatus)
		}
		add(m.field(w, "Expects", expect)...)
	}
	add(m.field(w, "Every", short(c.cfg.Interval.D())+" · timeout "+short(c.cfg.Timeout.D()))...)
	if !c.checked {
		return lines
	}
	add(m.field(w, "Checked", clock(res.At, now))...)
	add(m.field(w, "Status", since(c.change, level, now))...)

	add("", s.strong.Render("Last run"))
	if res.Err != nil {
		add(m.field(w, "Error", errtext.Full(res.Err))...)
	}
	add(m.field(w, "Warning", res.Warning)...)
	if res.StatusCode != 0 {
		add(m.field(w, "Response", joinDot(fmt.Sprint(res.StatusCode), res.Proto))...)
	}
	add(m.field(w, "Latency", formatMillis(res.Latency))...)
	add(m.field(w, "Address", res.RemoteAddr)...)
	add(m.field(w, "Ended at", res.FinalURL)...)
	if days, ok := res.CertDaysLeft(now); ok {
		text := fmt.Sprintf("expires in %s, on %s", count(days, "day"), res.CertExpiry.Local().Format("2 Jan 2006"))
		switch {
		case days < 0:
			text = "expired on " + res.CertExpiry.Local().Format("2 Jan 2006")
		case days == 0:
			text = "expires today"
		}
		add(m.field(w, "TLS cert", text)...)
		add(m.field(w, "Issued by", res.CertIssuer)...)
	}
	add(m.field(w, "Resolves", strings.Join(res.Addrs, ", "))...)

	add("", s.strong.Render("Last "+count(len(c.samples), "run")))
	add(m.sparkline(c.samples, min(w, maxSamples, len(c.samples))))
	var good []time.Duration
	for _, sm := range c.samples {
		if sm.ok {
			good = append(good, sm.latency)
		}
	}
	failed := len(c.samples) - len(good)
	var stats string
	if len(good) > 0 {
		slices.Sort(good)
		stats = joinDot("min "+formatMillis(good[0]), "median "+formatMillis(good[len(good)/2]),
			"max "+formatMillis(good[len(good)-1]))
	}
	if failed > 0 {
		stats = joinDot(stats, fmt.Sprintf("%d failed", failed))
	}
	add(s.muted.Render(truncate(stats, w)))
	return lines
}

// short writes a duration the way the config does: "1m", not "1m0s".
func short(d time.Duration) string {
	s := d.String()
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}
	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}
	return s
}

// titled is a section heading with a count, e.g. "Incidents (2)".
func titled(name string, n int) string {
	if n == 0 {
		return name
	}
	return fmt.Sprintf("%s (%d)", name, n)
}

func boolRank(b bool) int {
	if b {
		return 1
	}
	return 0
}

// wrap breaks text into lines of at most w cells.
func wrap(text string, w int) []string {
	return strings.Split(ansi.Wrap(text, max(w, 8), ""), "\n")
}

// clock is a time of day, with the date when it is not today.
func clock(t, now time.Time) string {
	if t.IsZero() {
		return ""
	}
	t, now = t.Local(), now.Local()
	if t.YearDay() == now.YearDay() && t.Year() == now.Year() {
		return t.Format("15:04:05")
	}
	return t.Format("2 Jan 15:04")
}

// window is when a maintenance runs, e.g. "Fri 20 Dec 14:00 to 16:00".
func window(mt statuspage.Maintenance, now time.Time) string {
	if mt.From.IsZero() {
		return ""
	}
	from := mt.From.Local()
	out := from.Format("Mon 2 Jan 15:04")
	if until := mt.Until.Local(); !mt.Until.IsZero() {
		if until.YearDay() == from.YearDay() && until.Year() == from.Year() {
			out += " to " + until.Format("15:04")
		} else {
			out += " to " + until.Format("Mon 2 Jan 15:04")
		}
	}
	return out
}
