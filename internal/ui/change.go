package ui

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
)

// change remembers when a row's status last changed, so the row can be
// highlighted for a moment and its detail view can say "since 14:02".
type change struct {
	at   time.Time
	from Level
}

// note records a change of level. The first result is not a change. It
// returns the command that redraws the screen when the highlight is over.
func (c *change) note(first bool, was, now Level, at time.Time) tea.Cmd {
	if first || was == now {
		return nil
	}
	c.at, c.from = at, was
	return tea.Tick(flashFor, func(time.Time) tea.Msg { return redrawMsg{} })
}

func (c change) flashing(now time.Time) bool {
	return !c.at.IsZero() && now.Sub(c.at) < flashFor
}

// matches reports whether any of the fields contains the filter, which is
// already lower case. An empty filter matches everything.
func matches(filter string, fields ...string) bool {
	if filter == "" {
		return true
	}
	for _, f := range fields {
		if strings.Contains(strings.ToLower(f), filter) {
			return true
		}
	}
	return false
}

func noMatch(filter string) string {
	return fmt.Sprintf("Nothing matches %q. Press esc to clear the filter.", filter)
}

// moveWithin moves a cursor delta steps through the visible indexes and
// returns the index it lands on. A cursor that is not visible goes to the
// first one that is.
func moveWithin(visible []int, cursor, delta int) int {
	if len(visible) == 0 {
		return max(cursor, 0)
	}
	// A cursor that is not visible lands on the nearest row above it.
	at := 0
	for i, v := range visible {
		if v == cursor {
			at = i + delta
			break
		}
		if v < cursor {
			at = i
		}
	}
	return visible[min(max(at, 0), len(visible)-1)]
}
