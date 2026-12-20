package ui

import (
	"fmt"
	"strings"
	"time"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// Layout breakpoints, in terminal cells.
const (
	wideMinWidth     = 100 // two columns from here up
	wideMinHeight    = 20
	stackedMinWidth  = 44 // below either of these, one compact list
	stackedMinHeight = 23

	networkPanelHeight = 15 // room for four history rows
	minPanelHeight     = 7
	leftColumnMin      = 54 // fits a full IPv6 address
	leftColumnMax      = 60
)

type layout int

const (
	layoutWide layout = iota
	layoutStacked
	layoutCompact
)

func (m Model) layout() layout {
	switch {
	case m.width >= wideMinWidth && m.height >= wideMinHeight:
		return layoutWide
	case m.width >= stackedMinWidth && m.height >= stackedMinHeight:
		return layoutStacked
	}
	return layoutCompact
}

// View renders the whole screen.
func (m Model) View() tea.View {
	v := tea.NewView(m.render())
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion // for the wheel
	v.WindowTitle = "bounatsa"
	return v
}

func (m Model) render() string {
	if m.width <= 0 || m.height <= 0 {
		return ""
	}

	// One row for the header, one of air under it, one for the footer.
	bodyH := max(m.height-3, 0)
	var body []string
	switch layout := m.layout(); {
	case m.detail != nil:
		body = m.detailBody(m.width-2, bodyH)
	case layout == layoutWide:
		body = m.wideBody(m.width-2, bodyH)
	case layout == layoutStacked:
		body = m.stackedBody(m.width-2, bodyH)
	default:
		body = m.compactBody(m.width-4, bodyH)
		for i := range body {
			body[i] = " " + body[i] // line up with the header text
		}
	}

	rows := make([]string, 0, m.height)
	rows = append(rows, m.header(), "")
	for _, line := range body {
		rows = append(rows, " "+line)
	}
	rows = append(rows, m.footer())
	screen := strings.Join(fit(rows, m.width, m.height), "\n")

	switch {
	case m.form != nil:
		screen = m.overlay(screen, m.formBox())
	case m.confirm != nil:
		screen = m.overlay(screen, m.confirmBox())
	case m.showHelp:
		screen = m.overlay(screen, m.helpBox())
	}
	return screen
}

// header is the one line that says whether the sea is calm.
func (m Model) header() string {
	s := m.styles
	level, text := m.headline()
	style := s.level(level)
	if level == Up {
		style = s.accent // the calm sea
	}
	left := style.Bold(true).Render(level.Symbol()+" bounatsa") + style.Render(": "+text)

	var right string
	switch {
	case m.refreshing():
		right = m.spin.View() + s.muted.Render(" refreshing")
	case !m.updatedAt.IsZero():
		right = s.muted.Render("updated " + m.updatedAt.Format("15:04:05"))
	}
	return "  " + spread(left, right, m.width-4)
}

func (m Model) footer() string {
	s := m.styles
	// On a narrow terminal, hints go one at a time from the front: the
	// last ones, help and quit, are the ones a newcomer needs.
	hints := m.keys.short()
	if m.detail != nil {
		hints = m.keys.detailShort()
	}
	var left string
	for ; len(hints) > 0; hints = hints[1:] {
		parts := make([]string, 0, len(hints))
		for _, b := range hints {
			parts = append(parts, s.key.Render(b.Help().Key)+" "+s.muted.Render(b.Help().Desc))
		}
		left = strings.Join(parts, s.muted.Render("  ·  "))
		if lipgloss.Width(left) <= m.width-4 {
			break
		}
	}
	text := m.notice
	switch {
	case m.filtering:
		// The prompt takes the row while it is being typed into.
		left = s.accent.Bold(true).Render("/ ") + m.filter + s.accent.Render("█")
		text = "enter keep · esc clear"
	case text == "" && m.filter != "":
		text = "filter: " + m.filter + " · esc clears"
	}
	notice := s.muted.Render(text)
	if !m.filtering && text != "" && lipgloss.Width(left)+lipgloss.Width(notice)+2 > m.width-4 {
		// A notice is brief and the key hints come back, so it wins the row.
		left, notice = notice, ""
	}
	return "  " + spread(left, notice, m.width-4)
}

// wideBody is two columns: identity on the left, and on the right the
// providers, as tall as they need, over the checks.
func (m Model) wideBody(w, h int) []string {
	leftW := min(max(w*40/100, leftColumnMin), leftColumnMax)
	rightW := w - leftW - 1
	provH := min(max(m.providersHeight(), minPanelHeight), h/2)

	left := m.networkPanel(leftW, h)
	right := append(m.providersPanel(rightW, provH), m.checksPanel(rightW, h-provH)...)

	rows := make([]string, h)
	for i := range rows {
		rows[i] = left[i] + " " + right[i]
	}
	return rows
}

// stackedBody is one column. The identity panel gives up its history, then
// its padding, before the lists below it get squeezed.
func (m Model) stackedBody(w, h int) []string {
	netH := max(min(networkPanelHeight, h-2*minPanelHeight), 0)
	rest := h - netH
	provH := min(max(m.providersHeight(), minPanelHeight), rest/2)
	rows := m.networkPanel(w, netH)
	rows = append(rows, m.providersPanel(w, provH)...)
	return append(rows, m.checksPanel(w, rest-provH)...)
}

// providersHeight is the height the providers panel would like: a row per
// provider, the lines explaining any trouble, and its frame.
func (m Model) providersHeight() int {
	const frame = 4 // border and padding, top and bottom
	return len(m.prov.items) + m.prov.extraLines(time.Now()) + frame
}

// compactBody is a single borderless list for very small terminals. When
// it cannot all fit, the identity section shrinks to the two addresses, and
// then the lists share what is left, the focused one first.
func (m Model) compactBody(w, h int) []string {
	s := m.styles
	nProv, nChecks := max(len(m.prov.visible()), 1), max(len(m.checks.visible()), 1)

	netH, provH, checksH := 4, nProv, nChecks
	const headings = 3
	if headings+netH+provH+checksH > h {
		netH = 2
	}
	if over := headings + netH + provH + checksH - h; over > 0 {
		room := max(h-headings-netH, 2)
		first, second := &checksH, &provH
		if m.focus == panelProviders {
			first, second = second, first
		}
		// The focused list keeps what it needs, as long as the other
		// keeps a row.
		*first = min(*first, room-1)
		*second = max(min(*second, room-*first), 1)
	}

	heading := func(id panelID, title string, shown, total int) string {
		if shown < total {
			title += fmt.Sprintf(" · %d of %d", shown, total)
		}
		if m.focus == id {
			return s.accent.Bold(true).Render(title)
		}
		return s.muted.Render(title)
	}
	provRows := []string{s.muted.Render(noProviders)}
	if len(m.prov.items) > 0 {
		provRows = m.providerLines(w, provH, m.focus == panelProviders)
	}
	checkRows := []string{s.muted.Render(noChecks)}
	if len(m.checks.items) > 0 {
		checkRows = m.checkLines(w, checksH, m.focus == panelChecks)
	}
	sections := [][]string{
		append([]string{heading(panelNetwork, "Network", 0, 0)}, m.networkLines(w, netH)...),
		append([]string{heading(panelProviders, "Providers", provH, nProv)}, provRows...),
		append([]string{heading(panelChecks, "My checks", checksH, nChecks)}, checkRows...),
	}
	count := 0
	for _, sec := range sections {
		count += len(sec)
	}
	// Air between sections, when there is a row to spare for each gap.
	airy := count+len(sections)-1 <= h

	var rows []string
	for i, sec := range sections {
		if i > 0 && airy {
			rows = append(rows, "")
		}
		rows = append(rows, sec...)
	}
	return fit(rows, w, h)
}

func (m Model) networkPanel(w, h int) []string {
	return m.panel(panelNetwork, "Network", w, h, 5, m.networkLines)
}

const (
	noProviders = "No providers yet. Add one under providers: in the config."
	noChecks    = "No checks yet. Press a to add one."
)

func (m Model) providersPanel(w, h int) []string {
	body := m.placeholder(noProviders)
	if len(m.prov.items) > 0 {
		focused := m.focus == panelProviders
		body = func(w, h int) []string { return m.providerLines(w, h, focused) }
	}
	return m.panel(panelProviders, "Providers", w, h, max(len(m.prov.items), 1), body)
}

func (m Model) checksPanel(w, h int) []string {
	body := m.placeholder(noChecks)
	if len(m.checks.items) > 0 {
		focused := m.focus == panelChecks
		body = func(w, h int) []string { return m.checkLines(w, h, focused) }
	}
	return m.panel(panelChecks, "My checks", w, h, max(len(m.checks.items), 1), body)
}

// placeholder centers a muted message in a panel body.
func (m Model) placeholder(text string) func(w, h int) []string {
	return func(w, h int) []string {
		rows := make([]string, 0, h)
		for range (h - 1) / 2 {
			rows = append(rows, "")
		}
		text := ansi.Truncate(text, w, "…")
		pad := strings.Repeat(" ", max((w-lipgloss.Width(text))/2, 0))
		rows = append(rows, pad+m.styles.muted.Render(text))
		return fit(rows, w, h)
	}
}

// panel draws a rounded box of exactly w by h cells with the title set into
// its top border. body is asked for lines that fit inside; want is how many
// lines it needs to say what matters.
func (m Model) panel(id panelID, title string, w, h, want int, body func(w, h int) []string) []string {
	return m.frame(m.focus == id, title, "", w, h, want, body)
}

// frame is panel without the notion of focus, and with an optional note
// set into the bottom border.
func (m Model) frame(focused bool, title, foot string, w, h, want int, body func(w, h int) []string) []string {
	if h < 3 || w < 12 {
		return fit(nil, w, max(h, 0))
	}
	s := m.styles
	border, titleStyle := s.border, s.muted
	if focused {
		// Focus is color and weight, so it survives a monochrome terminal.
		border, titleStyle = s.accent, s.accent.Bold(true)
	}

	const padX = 2
	// Air above and below the content, unless the content needs the rows.
	padY := 0
	if h-4 >= want {
		padY = 1
	}
	innerW, innerH := w-2-2*padX, h-2-2*padY

	title = ansi.Truncate(title, w-6, "…")
	top := border.Render("╭─") + titleStyle.Render(" "+title+" ") +
		border.Render(strings.Repeat("─", max(w-5-lipgloss.Width(title), 0))+"╮")
	side := border.Render("│")
	gap := strings.Repeat(" ", padX)
	blank := side + strings.Repeat(" ", w-2) + side

	rows := make([]string, 0, h)
	rows = append(rows, top)
	for range padY {
		rows = append(rows, blank)
	}
	for _, line := range fit(body(innerW, innerH), innerW, innerH) {
		rows = append(rows, side+gap+line+gap+side)
	}
	for range padY {
		rows = append(rows, blank)
	}
	bottom := border.Render("╰" + strings.Repeat("─", w-2) + "╯")
	if foot = ansi.Truncate(foot, w-6, "…"); foot != "" {
		bottom = border.Render("╰"+strings.Repeat("─", max(w-5-lipgloss.Width(foot), 0))) +
			s.muted.Render(" "+foot+" ") + border.Render("─╯")
	}
	return append(rows, bottom)
}

// helpBox is the keyboard reference shown by "?".
func (m Model) helpBox() string {
	s := m.styles

	keyW := 0
	for _, g := range m.keys.groups() {
		for _, b := range g.bindings {
			keyW = max(keyW, lipgloss.Width(b.Help().Key))
		}
	}

	var b strings.Builder
	b.WriteString(s.accent.Bold(true).Render("Keyboard"))
	for _, g := range m.keys.groups() {
		b.WriteString("\n\n" + s.muted.Render(g.title))
		for _, bind := range g.bindings {
			b.WriteString("\n" + s.key.Render(padRight(bind.Help().Key, keyW)) + "   " + bind.Help().Desc)
		}
	}
	b.WriteString("\n\n" + s.muted.Render("? or esc to close"))

	return lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(s.accentColor).
		Padding(1, 3).
		Render(b.String())
}

// dialog frames the content of a dialog box under a title.
func (m Model) dialog(title, content string) string {
	s := m.styles
	return lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(s.accentColor).
		Padding(1, 3).
		Render(s.accent.Bold(true).Render(title) + "\n\n" + content)
}

// formBox is the add-check form.
func (m Model) formBox() string {
	return m.dialog("New check", m.form.form.View())
}

// confirmBox asks before deleting a check.
func (m Model) confirmBox() string {
	s := m.styles
	hint := func(b key.Binding) string {
		return s.key.Render(b.Help().Key) + " " + s.muted.Render(b.Help().Desc)
	}
	name := truncate(m.confirm.name, max(m.width-24, 8))
	return m.dialog("Delete check",
		"Stop checking "+s.strong.Render(name)+" and remove it from the config?\n\n"+
			hint(m.keys.Yes)+s.muted.Render("  ·  ")+hint(m.keys.No))
}

// overlay draws box centered over screen.
func (m Model) overlay(screen, box string) string {
	bw, bh := lipgloss.Size(box)
	if bw > m.width || bh > m.height {
		// No room for a floating box: show the help on its own.
		return strings.Join(fit(strings.Split(box, "\n"), m.width, m.height), "\n")
	}
	x, y := (m.width-bw)/2, (m.height-bh)/2
	return lipgloss.NewCompositor(
		lipgloss.NewLayer(screen),
		lipgloss.NewLayer(box).X(x).Y(y).Z(1),
	).Render()
}

// fit returns exactly h lines, each exactly w cells wide: long lines are cut
// with an ellipsis, short ones padded, missing ones blank.
func fit(lines []string, w, h int) []string {
	w, h = max(w, 0), max(h, 0)
	out := make([]string, h)
	for i := range out {
		var line string
		if i < len(lines) {
			line = lines[i]
		}
		if lipgloss.Width(line) > w {
			line = ansi.Truncate(line, w, "…")
		}
		out[i] = line + strings.Repeat(" ", w-lipgloss.Width(line))
	}
	return out
}

// spread puts left and right at the two ends of a line w cells wide. When
// they do not both fit, right is dropped.
func spread(left, right string, w int) string {
	gap := w - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 2 {
		return ansi.Truncate(left, max(w, 0), "…")
	}
	return left + strings.Repeat(" ", gap) + right
}

func truncate(s string, w int) string { return ansi.Truncate(s, max(w, 0), "…") }

func padRight(s string, w int) string {
	return s + strings.Repeat(" ", max(w-lipgloss.Width(s), 0))
}
