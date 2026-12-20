# bounatsa

**bounatsa: your network at a glance.** Bounatsa (μπουνάτσα) is what Greek sailors call a dead-calm sea: everything green.

![bounatsa in a terminal](docs/demo.gif)

One screen answers two questions: which IP am I leaving the internet from, and is everything I depend on up?

- **Network**: your public IPv4 and IPv6 addresses, looked up separately, with ISP, ASN, city and country. A change of address is highlighted and kept in a short history.
- **Providers**: the status pages of the services you rely on, with open incidents, maintenance and components. GitHub and Cloudflare are there to start with.
- **My checks**: your own HTTP(S), TCP and DNS checks, with latency, a sparkline, and the days left on TLS certificates.

The header is the summary: `● bounatsa: all clear` when everything is green, and otherwise the worst thing on the screen.

bounatsa is free and open source software under the [MIT License](LICENSE). It is provided as is, without warranty or support; see [License and disclaimer](#license-and-disclaimer).

## Screenshots

All of these are from `bounatsa --demo`, which shows made-up data.

| | |
| --- | --- |
| ![Everything green](docs/all-clear.png) A calm sea: every provider and check is up. | ![A provider's detail view](docs/provider-detail.png) `enter` on a provider: its incident, updates and components. |
| ![A check's detail view](docs/check-detail.png) `enter` on a check: the last run and its history. | ![The add-check form](docs/add-check.png) `a` adds a check, just after the public IP changed. |

## Install

bounatsa is a single static binary with no runtime dependencies.

**Download**: get the archive for your system from the [releases page](https://github.com/gobyte-software/bounatsa/releases), unpack it, and run `bounatsa` in a terminal. There are builds for macOS, Linux, Windows and FreeBSD.

On macOS, a binary downloaded with a browser is held back by Gatekeeper until you clear its quarantine flag:

```sh
xattr -d com.apple.quarantine bounatsa
```

**With Go** 1.27 or later:

```sh
go install github.com/gobyte-software/bounatsa@latest
```

**From source**:

```sh
git clone https://github.com/gobyte-software/bounatsa && cd bounatsa
go build -o bounatsa .
./bounatsa
```

To look around without touching the network or your config, run `./bounatsa --demo`. Everything it shows is made up.

## Keys

| Key | What it does |
| --- | --- |
| `tab` / `shift+tab` | next / previous panel |
| `↑` `↓` or `k` `j` | move within a panel, scroll a detail view |
| `enter` | open details: incidents and components for a provider, the last response for a check |
| `/` | filter providers and checks by name; `enter` keeps the filter, `esc` clears it |
| `r` | refresh everything now |
| `a` | add a check |
| `d` | delete the selected check (asks first) |
| `?` | help |
| `esc` | go back |
| `q` | quit |

The mouse wheel moves the selection and scrolls detail views. Because bounatsa listens for the mouse, selecting text to copy needs your terminal's modifier key: Option in iTerm2 and Terminal.app, Shift in most others.

Status is always a symbol as well as a colour: `●` up, `◐` degraded, `○` down, `?` unknown.

## Configuration

The config lives at `~/.config/bounatsa/config.yaml` (or under `$XDG_CONFIG_HOME`), and is created with defaults on first run. `--config PATH` uses another file.

```yaml
network:
  # Returns your public IP as plain text (or JSON with an "ip" field).
  # Asked once over IPv4 and once over IPv6.
  ip_url: https://icanhazip.com
  # Returns JSON details for an address. Only asked when your IP changes.
  info_url: https://ipwho.is/{ip}
  interval: 60s
  timeout: 5s

providers:
  - name: GitHub
    type: statuspage
    url: https://www.githubstatus.com
  - name: Cloudflare
    type: statuspage
    url: https://www.cloudflarestatus.com
    # Follow only the parts you depend on:
    components: [CDN/Cache, DNS, Workers]

checks:
  - name: Website
    type: http            # http, tcp or dns
    target: https://example.com
    expect_status: 200    # leave out to accept any 2xx
    interval: 30s
    timeout: 5s
  - name: Database
    type: tcp
    target: db.example.com:5432
  - name: Mail
    type: dns
    target: mail.example.com
```

Things worth knowing:

- **Providers** use the Atlassian Statuspage API, so the `url` must serve `/api/v2/summary.json`. Most hosted status pages do. A provider's `interval` and `timeout` default to 60s and 10s.
- **Large status pages are rarely all green.** Cloudflare lists several hundred components. Name the ones you care about under `components` and only those decide the provider's status.
- **HTTP checks follow redirects** and judge the final response. A certificate with fewer than 14 days left makes the check degraded.
- **Adding or deleting a check in the app rewrites the `checks:` list** in the file. Comments elsewhere in the file are kept; comments inside that list are not.
- **The IP history is kept in memory** and starts again each run.
- Both network endpoints are keyless and can be swapped. `ip_url` may be anything that answers with your address; `info_url` understands the JSON of ipwho.is, ipinfo.io, ipapi.co, ifconfig.co, ip-api.com and ip.sb.

## What it does on your machine

- **Network**: it makes ordinary outbound requests only. It asks `ip_url` for your public address, sends that address to `info_url` to learn the ISP and location, reads the status pages you list, and runs your checks (an HTTP GET, a TCP connect or a DNS lookup). With the default config that means icanhazip.com, ipwho.is, githubstatus.com and cloudflarestatus.com. It listens on no port.
- **Files**: it reads and writes one file, its config. Nothing else is created, changed or deleted.
- **Privacy**: there is no telemetry, no account and no update check. Nothing is sent anywhere except the requests above.
- **Privileges**: it needs none. Do not run it as root.
- **Untrusted text**: names and messages from status pages, IP services and failing checks have control characters removed before they are drawn, so they cannot send escape sequences to your terminal.

Your checks contact whatever you point them at, as often as you say (at most once every 5 seconds). Only check services you own or are allowed to monitor. The third-party services bounatsa talks to have their own terms and rate limits, which are yours to follow; if you use it at work, check that the IP services in your config allow commercial use, or point `ip_url` and `info_url` at ones that do.

## Development

```sh
go test ./...                              # unit tests and teatest UI flows
go build -o bounatsa . && vhs demo.tape    # record docs/demo.gif again
goreleaser release --snapshot --clean      # build release archives locally
```

To publish a release, push a version tag: `git tag v0.1.0 && git push origin v0.1.0`. The workflow in `.github/workflows/release.yml` builds the archives and attaches them to a GitHub release.

The code is in five packages under `internal/`: `ip` (public address and details), `statuspage` (status pages), `checks` (HTTP, TCP and DNS checks), `config` (the YAML file) and `ui` (the Bubble Tea interface). `demo` is the made-up world behind `--demo`.

To support another kind of status page, such as PagerDuty or Uptime Kuma, implement `statuspage.Adapter` and add it to `statuspage.NewAdapter`.

## License and disclaimer

bounatsa is open source under the [MIT License](LICENSE). You may use, copy, modify and redistribute it, including commercially, as long as the copyright and license notice stay with it.

The software is provided "as is", without warranty of any kind, and the authors and copyright holders are not liable for any claim, damages or other liability arising from its use. There is no support obligation and no guarantee of fixes or future releases. What bounatsa shows is information, not a guarantee: do not rely on it as your only monitoring for anything that matters. See [LICENSE](LICENSE) for the full terms.

bounatsa is an independent project. It is not affiliated with or endorsed by GitHub, Cloudflare, Atlassian or any other service it can display; their names are used only to say what is being monitored. The libraries it is built with are under the MIT and BSD licenses.

To report a security problem, see [SECURITY.md](SECURITY.md).

Built with [Bubble Tea](https://github.com/charmbracelet/bubbletea), [Bubbles](https://github.com/charmbracelet/bubbles), [Lip Gloss](https://github.com/charmbracelet/lipgloss) and [Huh](https://github.com/charmbracelet/huh).
