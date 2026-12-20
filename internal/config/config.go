// Package config loads bounatsa's YAML configuration and writes a commented
// default file on first run.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/gobyte-software/bounatsa/internal/clean"
)

// Defaults applied to anything the file leaves out.
const (
	DefaultIPURL            = "https://icanhazip.com"
	DefaultInfoURL          = "https://ipwho.is/{ip}"
	DefaultNetworkInterval  = 60 * time.Second
	DefaultProviderInterval = 60 * time.Second
	DefaultProviderTimeout  = 10 * time.Second
	DefaultTimeout          = 5 * time.Second
	DefaultCheckInterval    = 30 * time.Second

	minInterval = 5 * time.Second
	minTimeout  = 500 * time.Millisecond
)

// Config is the whole configuration file.
type Config struct {
	Network   Network    `yaml:"network"`
	Providers []Provider `yaml:"providers"`
	Checks    []Check    `yaml:"checks"`
}

// Network configures the network identity panel.
type Network struct {
	// IPURL returns the caller's public IP, as plain text or as JSON with an
	// "ip" field. It is queried once over IPv4 and once over IPv6.
	IPURL string `yaml:"ip_url"`
	// InfoURL returns JSON details for an address. "{ip}" is replaced with
	// the address being looked up.
	InfoURL  string   `yaml:"info_url"`
	Interval Duration `yaml:"interval"`
	Timeout  Duration `yaml:"timeout"`
}

// Provider is a third-party status page to watch.
type Provider struct {
	Name string `yaml:"name"`
	Type string `yaml:"type"`
	URL  string `yaml:"url"`
	// Components narrows the provider to the named components. Empty means
	// the whole page.
	Components []string `yaml:"components,omitempty"`
	Interval   Duration `yaml:"interval,omitempty"`
	Timeout    Duration `yaml:"timeout,omitempty"`
}

// Check is a user-defined health check.
type Check struct {
	Name         string   `yaml:"name"`
	Type         string   `yaml:"type"`
	Target       string   `yaml:"target"`
	ExpectStatus int      `yaml:"expect_status,omitempty"`
	Interval     Duration `yaml:"interval,omitempty"`
	Timeout      Duration `yaml:"timeout,omitempty"`
}

// Duration is a time.Duration that reads and writes as "30s" in YAML.
type Duration time.Duration

// D returns the value as a time.Duration.
func (d Duration) D() time.Duration { return time.Duration(d) }

// MarshalYAML implements yaml.Marshaler.
func (d Duration) MarshalYAML() (any, error) { return time.Duration(d).String(), nil }

// UnmarshalYAML implements yaml.Unmarshaler. A bare number means seconds.
func (d *Duration) UnmarshalYAML(n *yaml.Node) error {
	var secs float64
	if n.Tag == "!!int" || n.Tag == "!!float" {
		if err := n.Decode(&secs); err != nil {
			return err
		}
		*d = Duration(secs * float64(time.Second))
		return nil
	}
	v, err := time.ParseDuration(strings.TrimSpace(n.Value))
	if err != nil {
		return fmt.Errorf("line %d: %q is not a duration (try 30s, 2m, 1h)", n.Line, n.Value)
	}
	*d = Duration(v)
	return nil
}

// Default returns the configuration used when no file exists.
func Default() Config {
	c := Config{
		Providers: []Provider{
			{Name: "GitHub", Type: "statuspage", URL: "https://www.githubstatus.com"},
			{Name: "Cloudflare", Type: "statuspage", URL: "https://www.cloudflarestatus.com"},
		},
		Checks: []Check{},
	}
	c.normalize()
	return c
}

// defaultFile is what gets written on first run. It must parse to Default();
// a test keeps the two in step.
const defaultFile = `# bounatsa: your network at a glance.
# Durations are written like 30s, 2m or 1h.

network:
  # Returns your public IP as plain text (or JSON with an "ip" field).
  # Asked once over IPv4 and once over IPv6.
  ip_url: https://icanhazip.com
  # Returns JSON details (ISP, ASN, city, country) for an address.
  # {ip} is replaced with the address. Only asked when your IP changes.
  info_url: https://ipwho.is/{ip}
  interval: 60s
  timeout: 5s

# Status pages to watch. "statuspage" is the Atlassian Statuspage API:
# the url must serve /api/v2/summary.json.
providers:
  - name: GitHub
    type: statuspage
    url: https://www.githubstatus.com
  - name: Cloudflare
    type: statuspage
    url: https://www.cloudflarestatus.com
    # A page this large is rarely all green. To follow only the parts you
    # depend on, name them as they appear on the page:
    # components: [CDN/Cache, DNS, Workers]

# Your own checks.
checks: []
#  - name: Example
#    type: http            # http, tcp or dns
#    target: https://example.com
#    expect_status: 200
#    interval: 30s
#    timeout: 5s
`

// Path returns the default config location: $XDG_CONFIG_HOME/bounatsa/config.yaml,
// falling back to ~/.config/bounatsa/config.yaml.
func Path() (string, error) {
	if x := os.Getenv("XDG_CONFIG_HOME"); x != "" && filepath.IsAbs(x) {
		return filepath.Join(x, "bounatsa", "config.yaml"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("cannot find your home directory: %w", err)
	}
	return filepath.Join(home, ".config", "bounatsa", "config.yaml"), nil
}

// Load reads the config at path. If the file does not exist it is created
// with defaults, and created is true.
func Load(path string) (cfg Config, created bool, err error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		if err := writeDefault(path); err != nil {
			return Config{}, false, err
		}
		return Default(), true, nil
	}
	if err != nil {
		return Config{}, false, fmt.Errorf("cannot read %s: %w", path, err)
	}
	cfg, err = Parse(data)
	if err != nil {
		return Config{}, false, fmt.Errorf("%s: %w", path, err)
	}
	return cfg, false, nil
}

// Parse decodes YAML and fills in defaults for anything missing.
func Parse(data []byte) (Config, error) {
	var c Config
	if err := yaml.Unmarshal(data, &c); err != nil {
		return Config{}, err
	}
	c.normalize()
	return c, nil
}

func writeDefault(path string) error {
	// Private to the user: targets can name internal hosts.
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("cannot create config directory: %w", err)
	}
	if err := os.WriteFile(path, []byte(defaultFile), 0o600); err != nil {
		return fmt.Errorf("cannot write default config: %w", err)
	}
	return nil
}

func (c *Config) normalize() {
	n := &c.Network
	if strings.TrimSpace(n.IPURL) == "" {
		n.IPURL = DefaultIPURL
	}
	if strings.TrimSpace(n.InfoURL) == "" {
		n.InfoURL = DefaultInfoURL
	}
	n.Interval = clamp(n.Interval, DefaultNetworkInterval, minInterval)
	n.Timeout = clamp(n.Timeout, DefaultTimeout, minTimeout)

	for i := range c.Providers {
		p := &c.Providers[i]
		// A config can be copied from someone else; draw nothing unsafe.
		p.Name, p.Type, p.URL = clean.Text(p.Name), clean.Text(p.Type), clean.Text(p.URL)
		clean.Texts(p.Components)
		if p.Type == "" {
			p.Type = "statuspage"
		}
		p.URL = strings.TrimRight(strings.TrimSpace(p.URL), "/")
		if p.Name == "" {
			p.Name = p.URL
		}
		p.Interval = clamp(p.Interval, DefaultProviderInterval, minInterval)
		p.Timeout = clamp(p.Timeout, DefaultProviderTimeout, minTimeout)
	}
	for i := range c.Checks {
		k := &c.Checks[i]
		k.Name, k.Type, k.Target = clean.Text(k.Name), clean.Text(k.Type), clean.Text(k.Target)
		k.Interval = clamp(k.Interval, DefaultCheckInterval, minInterval)
		k.Timeout = clamp(k.Timeout, DefaultTimeout, minTimeout)
		if k.Name == "" {
			k.Name = k.Target
		}
	}
	if c.Checks == nil {
		c.Checks = []Check{}
	}
}

// clamp returns def when d is unset and lo when d is too small to be useful.
func clamp(d Duration, def, lo time.Duration) Duration {
	switch {
	case d <= 0:
		return Duration(def)
	case d.D() < lo:
		return Duration(lo)
	}
	return d
}

// SaveChecks writes the list of checks back to the file at path, leaving
// everything else in it, comments included, as the user wrote it.
func SaveChecks(path string, checks []Check) error {
	var list yaml.Node
	if checks == nil {
		checks = []Check{}
	}
	if err := list.Encode(checks); err != nil {
		return err
	}

	// If the config is a symlink, say into a dotfiles repository, write
	// through it rather than replacing the link with a file.
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	// Keep the permissions the user gave the file.
	mode := fs.FileMode(0o600)
	if st, err := os.Stat(path); err == nil {
		mode = st.Mode().Perm()
	}

	var doc yaml.Node
	data, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		data = []byte(defaultFile)
	case err != nil:
		return fmt.Errorf("cannot read %s: %w", path, err)
	}
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		// An empty or unusual file: start a mapping to hold the checks.
		doc = yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{{Kind: yaml.MappingNode}}}
	}

	root := doc.Content[0]
	replaced := false
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value == "checks" {
			// The commented example belongs to the empty list, not to a
			// list with real entries above it.
			root.Content[i].FootComment = ""
			root.Content[i+1] = &list
			replaced = true
		}
	}
	if !replaced {
		root.Content = append(root.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: "checks"}, &list)
	}

	var out strings.Builder
	enc := yaml.NewEncoder(&out)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return err
	}
	if err := enc.Close(); err != nil {
		return err
	}

	// Write beside the file and rename, so a crash cannot leave half a config.
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("cannot create config directory: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".config-*.yaml")
	if err != nil {
		return fmt.Errorf("cannot write config: %w", err)
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.WriteString(out.String()); err != nil {
		tmp.Close()
		return fmt.Errorf("cannot write config: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("cannot write config: %w", err)
	}
	if err := os.Chmod(tmp.Name(), mode); err != nil {
		return fmt.Errorf("cannot write config: %w", err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("cannot write config: %w", err)
	}
	return nil
}
