# Cloud progress monitor

A small control panel (`cloudmon`) for the machines of an Oracle Cloud account. See [README.md](README.md) for what it does and how it is installed.

**This repository is public.** No account IDs, addresses, machine names, e-mail addresses or keys in code, tests, docs or commit messages.

| Path | What |
| --- | --- |
| `cmd/cloudmon` | config, `serve`, `fetch`, `set-password` |
| `internal/oci` | signed requests to Oracle's REST API; `ocitest` is a simulated account |
| `internal/monitor` | polling, hours, costs, prices |
| `internal/control` | start, stop, resize, create, delete: prepared, shown, then sent once |
| `internal/projects` | how far projects are, from Git: `fetch` writes reports, the page reads them |
| `internal/web` | pages without JavaScript, login |
| `deploy` | systemd units, example config |

## Rules

- Standard library only.
- Build and test on a 1 GB machine: `GOFLAGS=-p=1 GOGC=50 GOTMPDIR=$HOME/.cache go test ./...`, then `go vet ./...` and `gofmt -l .`.
- Every change at Oracle goes through `control.Prepare…` and `Run`: a question with the price first, the cost limit, a retry token, the action log. The one change without a question is `autoStop`: it only stops, and only machines named in the config. Never stop or delete the machine the program runs on.
- Test changes against `ocitest`. Never create, start, stop or delete a real machine without the owner's approval for that machine.
- An unknown price or a list that can't be read means refusing, not guessing.
