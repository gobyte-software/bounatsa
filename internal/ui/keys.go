package ui

import "charm.land/bubbles/v2/key"

type keyMap struct {
	Next     key.Binding
	Prev     key.Binding
	Up       key.Binding
	Down     key.Binding
	Open     key.Binding
	Filter   key.Binding
	PageUp   key.Binding
	PageDown key.Binding
	Top      key.Binding
	Bottom   key.Binding
	Refresh  key.Binding
	Add      key.Binding
	Delete   key.Binding
	Yes      key.Binding
	No       key.Binding
	Help     key.Binding
	Close    key.Binding
	Quit     key.Binding
	// ForceQuit works even where "q" is something else, like a typed letter.
	ForceQuit key.Binding
}

func defaultKeys() keyMap {
	return keyMap{
		Next:     key.NewBinding(key.WithKeys("tab"), key.WithHelp("tab", "next panel")),
		Prev:     key.NewBinding(key.WithKeys("shift+tab"), key.WithHelp("shift+tab", "previous panel")),
		Up:       key.NewBinding(key.WithKeys("k", "up"), key.WithHelp("↑/k", "move up")),
		Down:     key.NewBinding(key.WithKeys("j", "down"), key.WithHelp("↓/j", "move down")),
		Open:     key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "open details")),
		Filter:   key.NewBinding(key.WithKeys("/"), key.WithHelp("/", "filter by name")),
		PageUp:   key.NewBinding(key.WithKeys("pgup", "b"), key.WithHelp("pgup", "page up in details")),
		PageDown: key.NewBinding(key.WithKeys("pgdown", "space", "f"), key.WithHelp("pgdn", "page down in details")),
		Top:      key.NewBinding(key.WithKeys("g", "home")),
		Bottom:   key.NewBinding(key.WithKeys("G", "end")),
		Refresh:  key.NewBinding(key.WithKeys("r"), key.WithHelp("r", "refresh now")),
		Add:      key.NewBinding(key.WithKeys("a"), key.WithHelp("a", "add a check")),
		Delete:   key.NewBinding(key.WithKeys("d"), key.WithHelp("d", "delete the selected check")),
		Yes:      key.NewBinding(key.WithKeys("y"), key.WithHelp("y", "delete")),
		No:       key.NewBinding(key.WithKeys("n"), key.WithHelp("n", "keep")),
		Help:     key.NewBinding(key.WithKeys("?"), key.WithHelp("?", "help")),
		Close:    key.NewBinding(key.WithKeys("esc"), key.WithHelp("esc", "go back, clear the filter")),
		Quit:     key.NewBinding(key.WithKeys("q", "ctrl+c"), key.WithHelp("q", "quit")),

		ForceQuit: key.NewBinding(key.WithKeys("ctrl+c")),
	}
}

type keyGroup struct {
	title    string
	bindings []key.Binding
}

// groups is what the help overlay lists.
func (k keyMap) groups() []keyGroup {
	return []keyGroup{
		{"Move", []key.Binding{k.Next, k.Prev, k.Up, k.Down, k.PageUp, k.PageDown}},
		{"Act", []key.Binding{k.Open, k.Filter, k.Refresh, k.Add, k.Delete}},
		{"General", []key.Binding{k.Help, k.Close, k.Quit}},
	}
}

// short is the one-line hint in the footer.
func (k keyMap) short() []key.Binding {
	return []key.Binding{
		key.NewBinding(key.WithHelp("tab", "panels")),
		key.NewBinding(key.WithHelp("↑↓", "move")),
		key.NewBinding(key.WithHelp("enter", "details")),
		key.NewBinding(key.WithHelp("/", "filter")),
		key.NewBinding(key.WithHelp("r", "refresh")),
		key.NewBinding(key.WithHelp("a", "add")),
		k.Help,
		k.Quit,
	}
}

// detailShort is the footer hint while a detail view is open.
func (k keyMap) detailShort() []key.Binding {
	return []key.Binding{
		key.NewBinding(key.WithHelp("r", "refresh")),
		key.NewBinding(key.WithHelp("↑↓", "scroll")),
		key.NewBinding(key.WithHelp("esc", "back")),
		k.Help,
		k.Quit,
	}
}
