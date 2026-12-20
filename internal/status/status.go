// Package status defines the health levels shared by every part of bounatsa.
package status

// Level is the health of one thing on the dashboard. Every level has its own
// symbol, so the dashboard reads the same without color.
type Level int

// Levels, in no particular order. See Worst for how they combine.
const (
	Unknown Level = iota
	Up
	Degraded
	Down
)

// Symbol returns the glyph for the level.
func (l Level) Symbol() string {
	switch l {
	case Up:
		return "●"
	case Degraded:
		return "◐"
	case Down:
		return "○"
	}
	return "?"
}

func (l Level) String() string {
	switch l {
	case Up:
		return "up"
	case Degraded:
		return "degraded"
	case Down:
		return "down"
	}
	return "unknown"
}

// severity orders levels by how much attention they deserve.
func (l Level) severity() int {
	switch l {
	case Down:
		return 3
	case Degraded:
		return 2
	case Unknown:
		return 1
	}
	return 0
}

// Worst combines levels into the one a summary should show: any failure
// wins, then any degradation, then anything still unknown. With no levels
// it returns Up.
func Worst(levels ...Level) Level {
	out := Up
	for _, l := range levels {
		if l.severity() > out.severity() {
			out = l
		}
	}
	return out
}
