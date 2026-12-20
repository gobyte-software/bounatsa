# Contributing to bounatsa

Bug reports and pull requests are welcome. For anything larger than a small fix, please open an issue first so we can agree on the approach. Contributions are accepted under the project's [MIT License](LICENSE).

For security problems, do not open a public issue: see [SECURITY.md](SECURITY.md).

## Development

You need Go 1.27 or later. Recording the GIF needs [VHS](https://github.com/charmbracelet/vhs), and building release archives locally needs [GoReleaser](https://goreleaser.com).

```sh
go test ./...                              # unit tests and teatest UI flows
go build -o bounatsa . && vhs demo.tape    # record docs/demo.gif again
goreleaser release --snapshot --clean      # build release archives locally
```

To publish a release, push a version tag: `git tag v0.1.0 && git push origin v0.1.0`. The workflow in `.github/workflows/release.yml` builds the archives and attaches them to a GitHub release.

The code is in five packages under `internal/`: `ip` (public address and details), `statuspage` (status pages), `checks` (HTTP, TCP and DNS checks), `config` (the YAML file) and `ui` (the Bubble Tea interface). Beside them, `demo` is the made-up world behind `--demo`, and `clean` strips control characters from any text that comes from outside before it is drawn.

To support another kind of status page, such as PagerDuty or Uptime Kuma, implement `statuspage.Adapter` and add it to `statuspage.NewAdapter`.
