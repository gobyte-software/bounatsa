package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestDefaultFileMatchesDefault(t *testing.T) {
	got, err := Parse([]byte(defaultFile))
	if err != nil {
		t.Fatalf("default file does not parse: %v", err)
	}
	if want := Default(); !reflect.DeepEqual(got, want) {
		t.Fatalf("default file and Default() differ:\n got %+v\nwant %+v", got, want)
	}
}

func TestLoadCreatesFileOnFirstRun(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "bounatsa", "config.yaml")

	cfg, created, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !created {
		t.Error("created = false on first run")
	}
	if !reflect.DeepEqual(cfg, Default()) {
		t.Errorf("first run config is not the default: %+v", cfg)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("config file was not written: %v", err)
	}

	_, created, err = Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if created {
		t.Error("created = true on second run")
	}
}

func TestParseFillsDefaultsAndClamps(t *testing.T) {
	cfg, err := Parse([]byte(`
network:
  interval: 1s
providers:
  - url: https://status.example.com/
checks:
  - type: tcp
    target: example.com:443
    timeout: 2
`))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Network.IPURL != DefaultIPURL || cfg.Network.InfoURL != DefaultInfoURL {
		t.Errorf("urls not defaulted: %+v", cfg.Network)
	}
	if got := cfg.Network.Interval.D(); got != minInterval {
		t.Errorf("interval = %v, want it raised to %v", got, minInterval)
	}
	if got := cfg.Network.Timeout.D(); got != DefaultTimeout {
		t.Errorf("timeout = %v, want %v", got, DefaultTimeout)
	}
	p := cfg.Providers[0]
	if p.Type != "statuspage" || p.URL != "https://status.example.com" || p.Name != p.URL {
		t.Errorf("provider not normalized: %+v", p)
	}
	c := cfg.Checks[0]
	if c.Interval.D() != DefaultCheckInterval || c.Timeout.D() != 2*time.Second || c.Name != "example.com:443" {
		t.Errorf("check not normalized: %+v", c)
	}
}

func TestParseRejectsBadDuration(t *testing.T) {
	_, err := Parse([]byte("network:\n  interval: soon\n"))
	if err == nil || !strings.Contains(err.Error(), "not a duration") {
		t.Fatalf("err = %v, want a readable duration error", err)
	}
}

func TestPathHonoursXDG(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "/tmp/xdg")
	got, err := Path()
	if err != nil {
		t.Fatal(err)
	}
	if want := "/tmp/xdg/bounatsa/config.yaml"; got != want {
		t.Errorf("Path() = %q, want %q", got, want)
	}
}

func TestSaveChecksKeepsTheRestOfTheFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if _, _, err := Load(path); err != nil {
		t.Fatal(err)
	}

	added := []Check{
		{Name: "Example", Type: "http", Target: "https://example.com", ExpectStatus: 200,
			Interval: Duration(30 * time.Second), Timeout: Duration(5 * time.Second)},
		{Name: "SSH", Type: "tcp", Target: "example.com:22",
			Interval: Duration(time.Minute), Timeout: Duration(2 * time.Second)},
	}
	if err := SaveChecks(path, added); err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, want := range []string{
		"# bounatsa: your network at a glance.", // header comment
		"# Asked once over IPv4 and once over IPv6.",
		"# components: [CDN/Cache, DNS, Workers]",
		"interval: 1m0s",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("saved file lost %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "#  - name: Example") {
		t.Errorf("the commented example outlived the empty list:\n%s", text)
	}

	cfg, _, err := Load(path)
	if err != nil {
		t.Fatalf("saved file does not load: %v\n%s", err, text)
	}
	if !reflect.DeepEqual(cfg.Checks, added) {
		t.Errorf("checks = %+v, want %+v", cfg.Checks, added)
	}
	want := Default()
	want.Checks = added
	if !reflect.DeepEqual(cfg, want) {
		t.Errorf("saving changed something besides the checks:\n got %+v\nwant %+v", cfg, want)
	}

	// Deleting the last check leaves a valid, empty list.
	if err := SaveChecks(path, nil); err != nil {
		t.Fatal(err)
	}
	cfg, _, err = Load(path)
	if err != nil || len(cfg.Checks) != 0 {
		t.Errorf("after removing all checks: %+v, %v", cfg.Checks, err)
	}
}

func TestSaveChecksIntoFileWithoutChecksKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("# mine\nnetwork:\n  interval: 2m\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := SaveChecks(path, []Check{{Name: "DNS", Type: "dns", Target: "example.com"}}); err != nil {
		t.Fatal(err)
	}
	cfg, _, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Checks) != 1 || cfg.Network.Interval.D() != 2*time.Minute {
		t.Errorf("cfg = %+v", cfg)
	}
	if data, _ := os.ReadFile(path); !strings.HasPrefix(string(data), "# mine\n") {
		t.Errorf("comment lost:\n%s", data)
	}
}

func TestSaveChecksKeepsSymlinkAndPermissions(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "dotfiles", "config.yaml")
	link := filepath.Join(dir, "config.yaml")
	if err := os.MkdirAll(filepath.Dir(real), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(real, []byte("checks: []\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, link); err != nil {
		t.Skip("no symlinks here:", err)
	}

	if err := SaveChecks(link, []Check{{Name: "API", Type: "http", Target: "https://example.com"}}); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Lstat(link); err != nil || st.Mode()&os.ModeSymlink == 0 {
		t.Errorf("the config should still be a symlink (err %v)", err)
	}
	st, err := os.Stat(real)
	if err != nil {
		t.Fatal(err)
	}
	if got := st.Mode().Perm(); got != 0o640 {
		t.Errorf("permissions = %o, want the file's own 640", got)
	}
	data, _ := os.ReadFile(real)
	if !strings.Contains(string(data), "https://example.com") {
		t.Errorf("the check should be in the real file:\n%s", data)
	}
}

func TestFirstRunFileIsPrivate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bounatsa", "config.yaml")
	if _, created, err := Load(path); err != nil || !created {
		t.Fatalf("created=%v err=%v", created, err)
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := st.Mode().Perm(); got&0o077 != 0 {
		t.Errorf("a new config should be readable by its owner only, got %o", got)
	}
}

func TestControlCharactersAreStrippedFromConfig(t *testing.T) {
	cfg, err := Parse([]byte("checks:\n  - name: \"API\\e]0;x\\a\"\n    type: tcp\n    target: example.com:443\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Checks[0].Name; strings.ContainsAny(got, "\x1b\x07") {
		t.Errorf("name still has control characters: %q", got)
	}
}
