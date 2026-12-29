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
| `internal/news` | short news of other programs, from a file, for the news page |
| `internal/runs` | runs of another program, from a file, for the runs page |
| `internal/web` | pages without JavaScript, login |
| `deploy` | systemd units, example config |
| `.tasks/open`, `.tasks/archive` | tasks to do, tasks done |
| `docs` | plans of tasks that need one |

## Rules

- Standard library only.
- Build and test on a 1 GB machine: `GOFLAGS=-p=1 GOGC=50 GOTMPDIR=$HOME/.cache go test ./...`, then `go vet ./...` and `gofmt -l .`.
- Every change at Oracle goes through `control.Prepare…` and `Run`: a question with the price first, the cost limit, a retry token, the action log. The one change without a question is `autoStop`: it only stops, and only machines named in the config. Never stop or delete the machine the program runs on.
- Test changes against `ocitest`. Never create, start, stop or delete a real machine without the owner's approval for that machine.
- Tests cover at least 90% of the statements: `.github/coverage.sh` (it runs all tests, so it replaces `go test ./...`). GitHub fails below that. Test behaviour, above all what goes wrong; don't lower the limit or leave code out to reach it.
- New work begins as `.tasks/open/task-NN.md`: goal, what must be true at the end, notes. One that needs a plan refers to `docs/task-NN-plan.md`. When done, move the file to `.tasks/archive/` in the same commit, with the result. Numbers aren't used twice.
- Changes reach `master` by a pull request from a branch such as `task-NN-slug`. Its text says what was done, how it was tested and what wasn't. Wait until GitHub's checks have passed. The owner merges, or allows an agent to, which then merges only what it has reviewed.
- Review the code after every 2 to 5 commits: after 2 when they change what is sent to Oracle, the login or the automatic stop, after 5 when they are small. Note the last reviewed commit in `.tasks/review.md`. Fix what was found, or make it a task, before new work.
- An unknown price or a list that can't be read means refusing, not guessing.
