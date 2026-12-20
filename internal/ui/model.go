// Package ui is the Bubble Tea front end of bounatsa.
package ui

import (
	"context"
	"fmt"
	"net/netip"
	"strings"
	"time"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"

	"github.com/gobyte-software/bounatsa/internal/config"
	"github.com/gobyte-software/bounatsa/internal/errtext"
	"github.com/gobyte-software/bounatsa/internal/ip"
	"github.com/gobyte-software/bounatsa/internal/status"
)

// IPClient is what the network panel needs from internal/ip.
type IPClient interface {
	Public(ctx context.Context, fam ip.Family) (netip.Addr, error)
	Info(ctx context.Context, addr netip.Addr) (ip.Info, error)
}

// Options are the things New cannot work out from the config.
type Options struct {
	IP IPClient
	// Adapter returns the status page adapter for a provider type.
	Adapter AdapterFunc
	// Check runs one of the user's checks.
	Check CheckFunc
	// SaveChecks persists the list of checks after one is added or deleted.
	SaveChecks func([]config.Check) error
	// Dark says whether the terminal background is dark. The terminal is
	// asked again at startup, so this only decides the very first frame.
	Dark bool
	// Notice is shown once in the footer, e.g. "created ~/.config/…".
	Notice string
}

type panelID int

const (
	panelNetwork panelID = iota
	panelProviders
	panelChecks
	panelCount
)

const (
	flashFor  = 8 * time.Second // how long a changed value stays highlighted
	noticeFor = 8 * time.Second
)

// Model is the root Bubble Tea model.
type Model struct {
	cfg        config.Config
	ipc        IPClient
	runCheck   CheckFunc
	saveChecks func([]config.Check) error
	keys       keyMap
	styles     styles

	width, height int
	focus         panelID

	// At most one of these dialogs is open at a time.
	showHelp bool
	form     *addForm
	confirm  *confirmDelete

	// detail, when set, takes the place of the panels.
	detail *detailView

	filter    string // what the user typed after "/"
	filtering bool   // the filter is being typed

	notice    string
	noticeGen int // so an old notice's timer does not clear a newer one

	spin     spinner.Model
	spinning bool
	// manual is set while a refresh the user asked for is in flight. Only
	// then does the header say "refreshing": timed refreshes are silent.
	manual    bool
	updatedAt time.Time

	net    network
	prov   providers
	checks checkList
}

// New returns the model for the given config.
func New(cfg config.Config, opts Options) Model {
	m := Model{
		cfg:        cfg,
		ipc:        opts.IP,
		runCheck:   opts.Check,
		saveChecks: opts.SaveChecks,
		keys:       defaultKeys(),
		notice:     opts.Notice,
		spin:       spinner.New(spinner.WithSpinner(spinner.MiniDot)),
		prov:       newProviders(cfg.Providers, opts.Adapter),
		checks:     newCheckList(cfg.Checks),
	}
	m.setDark(opts.Dark)
	m.spinning = true // Init starts it
	return m
}

func (m *Model) setDark(isDark bool) {
	m.styles = newStyles(isDark)
	m.spin.Style = m.styles.accent
}

type (
	refreshTickMsg struct{}
	redrawMsg      struct{} // a highlight has run its course
	noticeDoneMsg  struct{ gen int }
)

// Init starts every lookup at once; nothing waits for anything else.
func (m Model) Init() tea.Cmd {
	cmds := []tea.Cmd{
		tea.RequestBackgroundColor,
		m.spin.Tick,
		lookupIP(m.ipc, ip.V4, m.timeout()),
		lookupIP(m.ipc, ip.V6, m.timeout()),
		m.prov.init(),
		m.checks.init(m.runCheck),
		m.scheduleRefresh(),
	}
	if m.notice != "" {
		cmds = append(cmds, m.noticeTimer())
	}
	return tea.Batch(cmds...)
}

func (m Model) timeout() time.Duration { return m.cfg.Network.Timeout.D() }

func (m Model) scheduleRefresh() tea.Cmd {
	return tea.Tick(m.cfg.Network.Interval.D(), func(time.Time) tea.Msg { return refreshTickMsg{} })
}

// say shows a message in the footer for a few seconds.
func (m *Model) say(text string) tea.Cmd {
	m.notice = text
	m.noticeGen++
	return m.noticeTimer()
}

func (m Model) noticeTimer() tea.Cmd {
	gen := m.noticeGen
	return tea.Tick(noticeFor, func(time.Time) tea.Msg { return noticeDoneMsg{gen: gen} })
}

// pending reports whether a spinner is on screen for a first result.
func (m Model) pending() bool {
	return m.net.pending() || m.prov.pending() || m.checks.pending()
}

func (m Model) loading() bool {
	return m.net.loading() || m.prov.loading() || m.checks.loading()
}

// refreshing is when the header says so: at startup, and during a refresh
// the user asked for.
func (m Model) refreshing() bool {
	return m.pending() || (m.manual && m.loading())
}

// Update handles one message.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	m, cmd := m.update(msg)
	if m.manual && !m.loading() {
		m.manual = false
	}
	// Whatever just happened may have put a spinner on screen.
	return m, tea.Batch(cmd, m.ensureSpinner())
}

func (m Model) update(msg tea.Msg) (Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		return m.updateForm(msg)

	case tea.BackgroundColorMsg:
		m.setDark(msg.IsDark())
		return m, nil

	case tea.KeyPressMsg:
		return m.handleKey(msg)

	case tea.MouseWheelMsg:
		if m.showHelp || m.form != nil || m.confirm != nil {
			return m, nil
		}
		delta := 1
		if msg.Button == tea.MouseWheelUp {
			delta = -1
		}
		if m.detail != nil {
			m.scrollDetail(3 * delta)
		} else {
			m.move(delta)
		}
		return m, nil

	case spinner.TickMsg:
		// The spinner only ticks while it is on screen, so an idle
		// dashboard costs nothing.
		if !m.refreshing() {
			m.spinning = false
			return m, nil
		}
		var cmd tea.Cmd
		m.spin, cmd = m.spin.Update(msg)
		return m, cmd

	case refreshTickMsg:
		return m, tea.Batch(m.net.refresh(m.ipc, m.timeout()), m.scheduleRefresh())

	case ipResultMsg:
		m.updatedAt = msg.at
		return m, m.net.gotIP(msg, m.ipc, m.timeout())

	case infoResultMsg:
		m.net.gotInfo(msg)
		return m, nil

	case providerResultMsg:
		m.updatedAt = time.Now()
		return m, m.prov.gotResult(msg)

	case providerTickMsg:
		return m, m.prov.gotTick(msg)

	case checkResultMsg:
		m.updatedAt = time.Now()
		return m, m.checks.gotResult(msg)

	case checkTickMsg:
		return m, m.checks.gotTick(msg, m.runCheck)

	case noticeDoneMsg:
		if msg.gen == m.noticeGen {
			m.notice = ""
		}
		return m, nil

	case redrawMsg:
		return m, nil
	}
	// Anything else may be the form's own business (cursor blinks, focus).
	return m.updateForm(msg)
}

func (m Model) handleKey(msg tea.KeyPressMsg) (Model, tea.Cmd) {
	switch {
	case m.form != nil:
		if key.Matches(msg, m.keys.Close) {
			m.form = nil
			return m, nil
		}
		return m.updateForm(msg)

	case m.confirm != nil:
		switch {
		case key.Matches(msg, m.keys.Yes):
			return m.deleteConfirmed()
		case key.Matches(msg, m.keys.No, m.keys.Close):
			m.confirm = nil
		case key.Matches(msg, m.keys.ForceQuit):
			return m, tea.Quit
		}
		return m, nil

	case m.showHelp:
		switch {
		case key.Matches(msg, m.keys.Quit):
			return m, tea.Quit
		case key.Matches(msg, m.keys.Help, m.keys.Close):
			m.showHelp = false
		}
		return m, nil

	case m.filtering:
		return m.typeFilter(msg)

	case m.detail != nil:
		return m.detailKey(msg)
	}

	switch {
	case key.Matches(msg, m.keys.Quit):
		return m, tea.Quit
	case key.Matches(msg, m.keys.Help):
		m.showHelp = true
	case key.Matches(msg, m.keys.Next):
		m.focus = (m.focus + 1) % panelCount
	case key.Matches(msg, m.keys.Prev):
		m.focus = (m.focus + panelCount - 1) % panelCount
	case key.Matches(msg, m.keys.Up):
		m.move(-1)
	case key.Matches(msg, m.keys.Down):
		m.move(1)
	case key.Matches(msg, m.keys.Open):
		m.openDetail()
	case key.Matches(msg, m.keys.Filter):
		m.filtering = true
	case key.Matches(msg, m.keys.Close):
		m.setFilter("")
	case key.Matches(msg, m.keys.Refresh):
		return m, m.refresh()
	case key.Matches(msg, m.keys.Add):
		m.form = newAddForm(m.styles, m.width)
		return m, m.form.form.Init()
	case key.Matches(msg, m.keys.Delete):
		if c, ok := m.checks.selected(); ok && m.focus == panelChecks {
			m.confirm = &confirmDelete{id: c.id, name: c.cfg.Name}
		}
	}
	return m, nil
}

// updateForm passes a message to the add-check form, if it is open, and
// acts when the form is finished.
func (m Model) updateForm(msg tea.Msg) (Model, tea.Cmd) {
	if m.form == nil {
		return m, nil
	}
	next, cmd := m.form.form.Update(msg)
	if f, ok := next.(*huh.Form); ok {
		m.form.form = f
	}
	switch m.form.form.State {
	case huh.StateAborted:
		m.form = nil
		return m, nil
	case huh.StateCompleted:
		c, err := m.form.check()
		m.form = nil
		if err != nil {
			return m, m.say("not added: " + errtext.Full(err))
		}
		m.focus = panelChecks
		m.setFilter("") // or the new check might be filtered out of sight
		return m, tea.Batch(m.checks.add(c, m.runCheck), m.persist("added "+c.Name))
	}
	return m, cmd
}

func (m Model) deleteConfirmed() (Model, tea.Cmd) {
	name := m.confirm.name
	m.checks.remove(m.confirm.id)
	m.confirm = nil
	return m, m.persist("deleted " + name)
}

// persist saves the checks to the config file and reports how it went.
func (m *Model) persist(done string) tea.Cmd {
	m.cfg.Checks = m.checks.configs()
	if m.saveChecks == nil {
		return m.say(done)
	}
	if err := m.saveChecks(m.cfg.Checks); err != nil {
		return m.say(done + ", but not saved: " + errtext.Short(err))
	}
	return m.say(done)
}

// typeFilter handles a key while the filter is being typed. The lists
// narrow with every keystroke.
func (m Model) typeFilter(msg tea.KeyPressMsg) (Model, tea.Cmd) {
	switch {
	case key.Matches(msg, m.keys.ForceQuit):
		return m, tea.Quit
	case key.Matches(msg, m.keys.Close):
		m.filtering = false
		m.setFilter("")
	case msg.Code == tea.KeyEnter:
		m.filtering = false
	case msg.Code == tea.KeyBackspace:
		if m.filter == "" {
			m.filtering = false
			break
		}
		r := []rune(m.filter)
		m.setFilter(string(r[:len(r)-1]))
	case msg.Code == tea.KeyUp:
		m.move(-1)
	case msg.Code == tea.KeyDown:
		m.move(1)
	case msg.Text != "":
		m.setFilter(m.filter + msg.Text)
	}
	return m, nil
}

func (m *Model) setFilter(text string) {
	m.filter = text
	folded := strings.ToLower(strings.TrimSpace(text))
	m.prov.setFilter(folded)
	m.checks.setFilter(folded)
}

// move moves the selection in the focused panel.
func (m *Model) move(delta int) {
	switch m.focus {
	case panelProviders:
		m.prov.move(delta)
	case panelChecks:
		m.checks.move(delta)
	}
}

// refresh re-runs everything that is not already in flight.
func (m *Model) refresh() tea.Cmd {
	m.manual = true
	return tea.Batch(
		m.net.refresh(m.ipc, m.timeout()),
		m.prov.refresh(),
		m.checks.refresh(m.runCheck),
	)
}

// ensureSpinner starts the spinner if one is on screen and it is not
// already running.
func (m *Model) ensureSpinner() tea.Cmd {
	if m.spinning || !m.refreshing() {
		return nil
	}
	m.spinning = true
	return m.spin.Tick
}

// headline is the worst status on the dashboard and a few words about it,
// for the header: one look says whether the sea is calm.
func (m Model) headline() (Level, string) {
	type item struct {
		name  string
		level Level
	}
	items := []item{{"network", m.net.level()}}
	for _, p := range m.prov.items {
		items = append(items, item{p.cfg.Name, p.level()})
	}
	for _, c := range m.checks.items {
		items = append(items, item{c.cfg.Name, c.level()})
	}

	levels := make([]Level, len(items))
	for i, it := range items {
		levels[i] = it.level
	}
	level := status.Worst(levels...)

	var names []string
	for _, it := range items {
		if it.level == level {
			names = append(names, it.name)
		}
	}
	switch {
	case level == Up:
		return level, "all clear"
	case level == Unknown && m.pending():
		return level, "checking"
	case len(names) == 1 && names[0] == "network":
		return level, "offline"
	case len(names) == 1:
		return level, names[0] + " " + level.String()
	}
	return level, fmt.Sprintf("%d %s", len(names), level)
}
