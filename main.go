// Command bounatsa is a terminal dashboard for your network: which IP you
// are leaving the internet from, and whether everything you depend on is up.
package main

import (
	"flag"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/gobyte-software/bounatsa/internal/checks"
	"github.com/gobyte-software/bounatsa/internal/config"
	"github.com/gobyte-software/bounatsa/internal/demo"
	"github.com/gobyte-software/bounatsa/internal/ip"
	"github.com/gobyte-software/bounatsa/internal/statuspage"
	"github.com/gobyte-software/bounatsa/internal/ui"
)

// version is set by GoReleaser at build time.
var version = "dev"

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "bounatsa:", err)
		os.Exit(1)
	}
}

func run() error {
	configFlag := flag.String("config", "", "path to the config file (default ~/.config/bounatsa/config.yaml)")
	versionFlag := flag.Bool("version", false, "print the version and exit")
	demoFlag := flag.Bool("demo", false, "show made-up data: no network, and the config file is left alone")
	flag.Parse()

	if *versionFlag {
		fmt.Println("bounatsa", version)
		return nil
	}

	if *demoFlag {
		world := demo.New()
		opts := ui.Options{
			IP: world, Adapter: world.Adapter, Check: world.Check,
			Dark:   guessDark(os.Getenv("COLORFGBG")),
			Notice: "demo: nothing here is real, and nothing is saved",
		}
		_, err := tea.NewProgram(ui.New(demo.Config(), opts)).Run()
		return err
	}

	path := *configFlag
	if path == "" {
		var err error
		if path, err = config.Path(); err != nil {
			return err
		}
	}
	cfg, created, err := config.Load(path)
	if err != nil {
		return err
	}

	userAgent := "bounatsa/" + version
	opts := ui.Options{
		IP: ip.New(cfg.Network.IPURL, cfg.Network.InfoURL, userAgent),
		Adapter: func(kind string) (statuspage.Adapter, error) {
			return statuspage.NewAdapter(kind, &http.Client{}, userAgent)
		},
		Check:      (&checks.Runner{UserAgent: userAgent}).Run,
		SaveChecks: func(list []config.Check) error { return config.SaveChecks(path, list) },
		Dark:       guessDark(os.Getenv("COLORFGBG")),
	}
	if created {
		opts.Notice = "created " + tildePath(path)
	}

	_, err = tea.NewProgram(ui.New(cfg, opts)).Run()
	return err
}

// guessDark decides the palette for the very first frame without asking
// the terminal, which could hold up startup for seconds on one that never
// answers. Bubble Tea asks in the background and the UI switches if this
// guess was wrong. COLORFGBG, where set, is "foreground;background".
func guessDark(colorfgbg string) bool {
	fields := strings.Split(colorfgbg, ";")
	bg, err := strconv.Atoi(fields[len(fields)-1])
	if err != nil {
		return true // most terminals are dark
	}
	return bg != 7 && bg != 15
}

// tildePath shortens a path under the home directory to ~/…
func tildePath(path string) string {
	if home, err := os.UserHomeDir(); err == nil && strings.HasPrefix(path, home+string(os.PathSeparator)) {
		return "~" + path[len(home):]
	}
	return path
}
