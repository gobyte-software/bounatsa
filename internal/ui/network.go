package ui

import (
	"context"
	"errors"
	"net/netip"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/gobyte-software/bounatsa/internal/errtext"
	"github.com/gobyte-software/bounatsa/internal/ip"
)

const maxHistory = 12

// famState is what we know about one address family.
type famState struct {
	loading bool // a lookup is in flight
	checked bool // at least one lookup has finished
	ok      bool // the last lookup succeeded
	addr    netip.Addr
	err     error

	prev      netip.Addr // the address before the last change
	changedAt time.Time
}

func (f famState) flashing(now time.Time) bool {
	return !f.changedAt.IsZero() && now.Sub(f.changedAt) < flashFor
}

// ipEvent is one entry in the history: an address we started using.
type ipEvent struct {
	at       time.Time
	addr     netip.Addr
	location string
}

// network is the state of the network identity panel.
type network struct {
	v4, v6 famState

	info        ip.Info
	infoFor     netip.Addr // the address info describes
	infoPending netip.Addr // the address being looked up, if any
	infoErr     error

	history []ipEvent // newest first
}

type ipResultMsg struct {
	fam  ip.Family
	addr netip.Addr
	err  error
	at   time.Time
}

type infoResultMsg struct {
	addr netip.Addr
	info ip.Info
	err  error
}

func lookupIP(c IPClient, fam ip.Family, timeout time.Duration) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		addr, err := c.Public(ctx, fam)
		return ipResultMsg{fam: fam, addr: addr, err: err, at: time.Now()}
	}
}

func lookupInfo(c IPClient, addr netip.Addr, timeout time.Duration) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		info, err := c.Info(ctx, addr)
		return infoResultMsg{addr: addr, info: info, err: err}
	}
}

func (n *network) fam(f ip.Family) *famState {
	if f == ip.V6 {
		return &n.v6
	}
	return &n.v4
}

// pending reports whether the panel is showing a spinner: a first lookup
// or a details lookup is out.
func (n network) pending() bool {
	return !n.v4.checked || !n.v6.checked || n.infoPending.IsValid()
}

func (n network) loading() bool { return n.v4.loading || n.v6.loading }

// level is Up when we can reach the internet over either family.
func (n network) level() Level {
	switch {
	case n.v4.ok || n.v6.ok:
		return Up
	case n.v4.checked && n.v6.checked:
		return Down
	}
	return Unknown
}

// primary is the address whose details are shown: IPv4 when there is one,
// IPv6 otherwise. It is invalid until that can be decided.
func (n network) primary() netip.Addr {
	switch {
	case n.v4.ok:
		return n.v4.addr
	case n.v4.checked && n.v6.ok:
		return n.v6.addr
	}
	return netip.Addr{}
}

// refresh starts a lookup for each family that is not already being looked up.
func (n *network) refresh(c IPClient, timeout time.Duration) tea.Cmd {
	var cmds []tea.Cmd
	for _, fam := range []ip.Family{ip.V4, ip.V6} {
		f := n.fam(fam)
		// Before the first answer, the lookups started by Init are still out.
		if f.loading || !f.checked {
			continue
		}
		f.loading = true
		cmds = append(cmds, lookupIP(c, fam, timeout))
	}
	// Retry details that failed last time.
	if p := n.primary(); p.IsValid() && n.infoErr != nil && !n.infoPending.IsValid() {
		n.infoPending = p
		cmds = append(cmds, lookupInfo(c, p, timeout))
	}
	return tea.Batch(cmds...)
}

func (n *network) gotIP(msg ipResultMsg, c IPClient, timeout time.Duration) tea.Cmd {
	var cmds []tea.Cmd

	f := n.fam(msg.fam)
	f.loading = false
	f.checked = true
	f.err = msg.err
	f.ok = msg.err == nil

	if f.ok && f.addr != msg.addr {
		if f.addr.IsValid() {
			// A real change, not the first answer: make it catch the eye.
			f.prev = f.addr
			f.changedAt = msg.at
			cmds = append(cmds, tea.Tick(flashFor, func(time.Time) tea.Msg { return redrawMsg{} }))
		}
		f.addr = msg.addr
		n.history = append([]ipEvent{{at: msg.at, addr: msg.addr}}, n.history...)
		if len(n.history) > maxHistory {
			n.history = n.history[:maxHistory]
		}
	}

	if p := n.primary(); p.IsValid() && p != n.infoFor && p != n.infoPending {
		n.infoPending = p
		cmds = append(cmds, lookupInfo(c, p, timeout))
	}
	return tea.Batch(cmds...)
}

func (n *network) gotInfo(msg infoResultMsg) {
	if msg.addr != n.infoPending {
		return // the address moved on while this was in flight
	}
	n.infoPending = netip.Addr{}
	if msg.err != nil {
		// Keep showing the old details only if they still describe this address.
		if n.infoFor != msg.addr {
			n.info, n.infoFor = ip.Info{}, netip.Addr{}
		}
		n.infoErr = msg.err
		return
	}
	n.info, n.infoFor, n.infoErr = msg.info, msg.addr, nil
	for i := range n.history {
		if n.history[i].addr == msg.addr {
			n.history[i].location = msg.info.ShortLocation()
		}
	}
}

// lines renders the panel body into at most h lines of at most w cells.
func (m Model) networkLines(w, h int) []string {
	n, s := m.net, m.styles
	now := time.Now()

	label := func(text string) string { return s.muted.Render(padRight(text, 6)) }

	famLine := func(fam ip.Family, f famState) string {
		head := label(fam.String())
		switch {
		case !f.checked:
			return head + m.spin.View() + s.muted.Render(" looking up")
		case f.ok && f.flashing(now):
			return head + s.up.Render(Up.Symbol()) + " " + s.flash.Render(" "+f.addr.String()+" ") +
				s.muted.Render("  changed, was "+f.prev.String())
		case f.ok:
			return head + s.up.Render(Up.Symbol()) + " " + s.strong.Render(f.addr.String())
		case errors.Is(f.err, ip.ErrUnavailable):
			return head + s.muted.Render(Down.Symbol()+" no "+fam.String())
		default:
			return head + s.down.Render(Down.Symbol()+" "+errtext.Short(f.err))
		}
	}

	detail := func(name, value string) string {
		head := label(name)
		switch {
		case value != "":
			return head + value
		case n.infoPending.IsValid() || n.level() == Unknown:
			return head + m.spin.View()
		case n.infoErr != nil:
			return head + s.muted.Render("unavailable: "+errtext.Short(n.infoErr))
		default:
			return head + s.muted.Render("—")
		}
	}

	ips := []string{famLine(ip.V4, n.v4), famLine(ip.V6, n.v6)}
	details := []string{detail("ISP", n.info.Network()), detail("Where", n.info.Location())}

	lines := ips
	if h >= 5 {
		lines = append(lines, "")
	}
	lines = append(lines, details...)

	// History takes whatever room is left, and needs a gap, a heading and
	// at least one row to be worth showing.
	if room := h - len(lines) - 2; room >= 1 && len(n.history) > 0 {
		lines = append(lines, "", s.muted.Render("Recent"))
		addrW := 0
		for _, e := range n.history[:min(room, len(n.history))] {
			addrW = max(addrW, len(e.addr.String()))
		}
		for _, e := range n.history[:min(room, len(n.history))] {
			row := s.muted.Render(e.at.Format("15:04")) + "  " + padRight(e.addr.String(), addrW)
			if e.location != "" {
				row += "  " + s.muted.Render(e.location)
			}
			lines = append(lines, row)
		}
	}

	return fit(lines, w, h)
}
