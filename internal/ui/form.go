package ui

import (
	"errors"
	"strconv"
	"strings"
	"sync"
	"time"

	"charm.land/huh/v2"
	"charm.land/lipgloss/v2"

	"github.com/gobyte-software/bounatsa/internal/checks"
	"github.com/gobyte-software/bounatsa/internal/config"
)

const formWidth = 52

// formValues is what the add-check form edits. It lives on the heap because
// the form holds pointers into it while the model is copied around.
type formValues struct {
	kind     kindValue
	target   string
	name     string
	expect   string
	interval string
	timeout  string
}

// kindValue is the selected check type. Huh computes the placeholders that
// depend on it in background commands, while the selector writes it from
// the event loop, so it needs a lock.
type kindValue struct {
	mu sync.Mutex
	v  string
}

// Get implements huh.Accessor.
func (k *kindValue) Get() string {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.v
}

// Set implements huh.Accessor.
func (k *kindValue) Set(v string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.v = v
}

// addForm is the "new check" dialog.
type addForm struct {
	form *huh.Form
	vals *formValues
}

func newAddForm(s styles, width int) *addForm {
	v := &formValues{
		kind:     kindValue{v: checks.HTTP},
		interval: config.DefaultCheckInterval.String(),
		timeout:  config.DefaultTimeout.String(),
	}

	// Titles share a width so the inline inputs line up.
	title := func(text string) string { return padRight(text, 9) }

	form := huh.NewForm(huh.NewGroup(
		huh.NewSelect[string]().
			Title(title("Type")).
			Options(
				huh.NewOption("HTTP(S)", checks.HTTP),
				huh.NewOption("TCP connect", checks.TCP),
				huh.NewOption("DNS lookup", checks.DNS),
			).
			Inline(true).
			Filtering(false).
			Accessor(&v.kind),
		huh.NewInput().
			Title(title("Target")).
			PlaceholderFunc(func() string {
				switch v.kind.Get() {
				case checks.TCP:
					return "example.com:443"
				case checks.DNS:
					return "example.com"
				}
				return "https://example.com/health"
			}, &v.kind.v).
			Inline(true).
			Value(&v.target).
			Validate(func(s string) error {
				return checks.Validate(config.Check{Type: v.kind.Get(), Target: s})
			}),
		huh.NewInput().
			Title(title("Name")).
			Placeholder("optional, defaults to the target").
			Inline(true).
			Value(&v.name),
		huh.NewInput().
			Title(title("Expect")).
			PlaceholderFunc(func() string {
				if v.kind.Get() != checks.HTTP {
					return "HTTP only"
				}
				return "HTTP status, blank for any 2xx"
			}, &v.kind.v).
			Inline(true).
			Value(&v.expect).
			Validate(func(s string) error {
				_, err := parseExpect(v.kind.Get(), s)
				return err
			}),
		huh.NewInput().
			Title(title("Every")).
			Inline(true).
			Value(&v.interval).
			Validate(durationAtLeast(5*time.Second)),
		huh.NewInput().
			Title(title("Timeout")).
			Inline(true).
			Value(&v.timeout).
			Validate(durationAtLeast(500*time.Millisecond)),
	)).
		WithTheme(formTheme(s)).
		WithWidth(min(formWidth, max(width-10, 20))).
		WithShowHelp(true)

	return &addForm{form: form, vals: v}
}

// check builds the config entry from a completed form.
func (f *addForm) check() (config.Check, error) {
	v := f.vals
	kind := v.kind.Get()
	c := config.Check{
		Name:   strings.TrimSpace(v.name),
		Type:   kind,
		Target: strings.TrimSpace(v.target),
	}
	if c.Name == "" {
		c.Name = c.Target
	}
	var err error
	if c.ExpectStatus, err = parseExpect(kind, v.expect); err != nil {
		return c, err
	}
	interval, err := time.ParseDuration(strings.TrimSpace(v.interval))
	if err != nil {
		return c, err
	}
	timeout, err := time.ParseDuration(strings.TrimSpace(v.timeout))
	if err != nil {
		return c, err
	}
	c.Interval, c.Timeout = config.Duration(interval), config.Duration(timeout)
	return c, checks.Validate(c)
}

// parseExpect reads the expected HTTP status. It is ignored for other kinds.
func parseExpect(kind, s string) (int, error) {
	s = strings.TrimSpace(s)
	if kind != checks.HTTP || s == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 100 || n > 599 {
		return 0, errors.New("status must be a number from 100 to 599")
	}
	return n, nil
}

func durationAtLeast(lo time.Duration) func(string) error {
	return func(s string) error {
		d, err := time.ParseDuration(strings.TrimSpace(s))
		if err != nil {
			return errors.New("write a duration like 30s or 2m")
		}
		if d < lo {
			return errors.New("must be at least " + lo.String())
		}
		return nil
	}
}

// formTheme dresses Huh in the dashboard's palette: the same single accent,
// the same muted text.
func formTheme(s styles) huh.Theme {
	return huh.ThemeFunc(func(bool) *huh.Styles {
		t := huh.ThemeBase(s.dark)

		f := &t.Focused
		f.Base = f.Base.BorderStyle(lipgloss.NormalBorder()).BorderForeground(s.accentColor)
		f.Title = s.accent.Bold(true)
		f.Description = s.muted
		f.ErrorIndicator = s.down.SetString(" *")
		f.ErrorMessage = s.down
		f.SelectSelector = s.accent.SetString("> ")
		f.NextIndicator = s.accent.MarginLeft(1).SetString("→")
		f.PrevIndicator = s.accent.MarginRight(1).SetString("←")
		f.TextInput.Cursor = s.accent
		f.TextInput.Placeholder = s.muted
		f.TextInput.Prompt = s.accent

		t.Blurred = t.Focused
		t.Blurred.Base = t.Blurred.Base.BorderStyle(lipgloss.HiddenBorder())
		t.Blurred.Title = s.muted
		t.Blurred.TextInput.Prompt = s.muted
		t.Blurred.NextIndicator = lipgloss.NewStyle()
		t.Blurred.PrevIndicator = lipgloss.NewStyle()

		t.Help.ShortKey = s.key
		t.Help.ShortDesc = s.muted
		t.Help.ShortSeparator = s.muted
		t.Help.FullKey = s.key
		t.Help.FullDesc = s.muted
		t.Help.FullSeparator = s.muted
		return t
	})
}

// confirmDelete is the "delete this check?" dialog.
type confirmDelete struct {
	id   int
	name string
}
