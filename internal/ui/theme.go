package ui

import (
	"image/color"

	"charm.land/lipgloss/v2"

	"github.com/gobyte-software/bounatsa/internal/status"
)

// Level is the shared health level; see package status.
type Level = status.Level

// The levels, re-exported for brevity.
const (
	Unknown  = status.Unknown
	Up       = status.Up
	Degraded = status.Degraded
	Down     = status.Down
)

// styles holds every style the UI uses. Body text keeps the terminal's own
// foreground, so it is right on any background; only accents are colored.
type styles struct {
	accent   lipgloss.Style // the one accent color: focus, calm sea, highlights
	muted    lipgloss.Style // labels, hints, secondary text
	border   lipgloss.Style // unfocused panel borders
	strong   lipgloss.Style // primary values
	up       lipgloss.Style
	degraded lipgloss.Style
	down     lipgloss.Style
	flash    lipgloss.Style // a value that has just changed
	key      lipgloss.Style // key names in help

	accentColor color.Color
	dark        bool
}

func newStyles(isDark bool) styles {
	ld := lipgloss.LightDark(isDark)
	c := func(light, dark string) color.Color {
		return ld(lipgloss.Color(light), lipgloss.Color(dark))
	}

	accent := c("#0A6F8A", "#5CC8DB") // Aegean
	fg := func(col color.Color) lipgloss.Style { return lipgloss.NewStyle().Foreground(col) }

	return styles{
		accent:      fg(accent),
		muted:       fg(c("#6B7280", "#8A93A3")),
		border:      fg(c("#C9CED6", "#414957")),
		strong:      lipgloss.NewStyle().Bold(true),
		up:          fg(c("#1A7F4B", "#6CCB8E")),
		degraded:    fg(c("#B45309", "#E6B450")),
		down:        fg(c("#B42318", "#F0787A")),
		flash:       fg(accent).Bold(true).Reverse(true),
		key:         lipgloss.NewStyle().Bold(true),
		accentColor: accent,
		dark:        isDark,
	}
}

// flashFor is the highlight for a row that has just changed to a level.
func (s styles) flashFor(l Level) lipgloss.Style {
	return s.level(l).Bold(true).Reverse(true)
}

// level returns the style for a status level.
func (s styles) level(l Level) lipgloss.Style {
	switch l {
	case Up:
		return s.up
	case Degraded:
		return s.degraded
	case Down:
		return s.down
	}
	return s.muted
}
