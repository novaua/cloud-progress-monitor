# Cloud progress monitor

A tiny control panel for the machines of an Oracle Cloud account: see them with their state, hours and estimated cost, start, stop and resize them, create new ones with the price shown first, and get what a Remote Desktop login needs. One Go binary without dependencies, made to run on the smallest instance.

- **Asks first**, but for one exception that you set up yourself, [automatic stop](#automatic-stop). Every other change shows what it does to the cost per 24 h, and is sent once: a double click or a lost answer doesn't make two machines.
- **A cost limit** (`maxPerDay`): it doesn't start, create or enlarge anything that takes all machines together over it. Machines started elsewhere aren't stopped by it.
- **A total budget** (`budget`), if you set one: the page shows what is used and left, and warns. It stops nothing.
- **Never stops or deletes the machine it runs on.** Deleting another one needs its name typed and a choice about its disk.
- **Local only.** It listens on a loopback address and refuses any other. You reach it through SSH.
- **Not an Oracle product**, and not connected with Oracle.

So far it creates Windows Server machines only. Planned: the progress of setup tasks, automatic start.

## Build

Go 1.27 or later:

```bash
go build ./cmd/cloudmon
go test ./...
```

On a machine with 1 GB of RAM, use `GOFLAGS=-p=1`. The first build takes some minutes.

GitHub runs the tests, which must cover at least 90% of the statements (`.github/coverage.sh`), `.github/checks.sh` (format, vet, no dependencies, no keys or account IDs in any commit, the program starts) and `govulncheck` on every push. It installs nothing anywhere.

## Set up

1. In Oracle Cloud, make a user of its own for the monitor, in a group that may manage machines and nothing else, and give it an API key:

   ```text
   Allow group <group> to manage instance-family in tenancy where target.compartment.id = '<compartment OCID>'
   Allow group <group> to manage volume-family in tenancy where target.compartment.id = '<compartment OCID>'
   Allow group <group> to use subnets in tenancy where target.compartment.id = '<compartment OCID>'
   Allow group <group> to use vnics in tenancy where target.compartment.id = '<compartment OCID>'
   Allow group <group> to inspect vnic-attachments in tenancy where target.compartment.id = '<compartment OCID>'
   Allow group <group> to inspect compartments in tenancy
   ```

   Reading works with these; creating a machine hasn't been tried with them yet. A new key and policy take a minute or two: until then the page shows 401, 404 or machines without a name.

2. Install:

   ```bash
   sudo useradd --system --no-create-home --shell /usr/sbin/nologin cloudmon
   sudo install -m 755 cloudmon /usr/local/bin/
   sudo install -d -o cloudmon -g cloudmon -m 700 /etc/cloudmon /etc/cloudmon/oci
   sudo install -o cloudmon -g cloudmon -m 600 deploy/config.example.json /etc/cloudmon/config.json
   sudo install -m 644 deploy/cloudmon.service /etc/systemd/system/
   ```

3. Put the user's OCI config and key into `/etc/cloudmon/oci`, owned by `cloudmon`, mode 600. `key_file` is the full path of the key. Keys with a passphrase aren't supported.
4. Set the page's password and start:

   ```bash
   sudo -u cloudmon cloudmon set-password     # later: also restart the service
   sudo systemctl daemon-reload
   sudo systemctl enable --now cloudmon
   ```

## Open the page

From your own computer:

```bash
ssh -L 8780:127.0.0.1:8780 <user>@<server>
```

Then open <http://127.0.0.1:8780>.

## Create a machine

This starts something that costs money. The page shows the price first, and nothing is made until you confirm.

1. Choose **New machine**, then start from **development PC** or **small agent PC**. Both only fill in the form; you can change everything.
2. Fill in the rest:

   | Field | What to choose |
   | --- | --- |
   | Name | 1 to 15 letters, digits or hyphens, starting with a letter; not the name of another machine |
   | System | Windows Server 2025 or 2022; the newest image is used |
   | Processor type | E5 is faster, E4 is cheaper |
   | OCPUs | 2 threads each. The Windows license is charged per OCPU, so fewer save the most |
   | Memory | 1 to 64 GB per OCPU |
   | Disk | at least 50 GB; it costs money while the machine is stopped, too |
   | Network | one that this server reaches, best a private one with a NAT gateway |
   | Public address | leave it off, unless the machine must be reached from the internet |

3. Press **Check the price**. It shows the price per 24 h running, running 8 h a day and stopped, and what all machines cost together. Over `maxPerDay` it refuses.
4. Press **Create**. The machine appears in the list as PROVISIONING, then RUNNING. Windows needs some more minutes for its first start: wait until the list says "Ready for Remote Desktop".
5. Log in as described under [Remote Desktop](#remote-desktop).
6. **Stop** it in the list when you don't need it: then only the disk costs money. Shutting down inside Windows may not stop the billing, so check that the list says STOPPED.

If it doesn't work:

| Message | What to do |
| --- | --- |
| No clear answer | Press **Try again**. It can't make a second machine |
| Oracle refused it: NotAuthorizedOrNotFound | The monitor's Oracle user lacks a right: compare its policy with [Set up](#set-up) |
| Oracle refused it: LimitExceeded or QuotaExceeded | Choose a smaller size or the other processor type, or ask Oracle for a higher limit |
| Out of host capacity | Oracle has no room now: try later, or the other processor type |
| The price or the cost limit can't be checked | Wait until the machine list can be read again |

## Resize a machine

Choose **Resize…** beside a stopped machine, type the new number of OCPUs and the memory, and check the price. After you confirm, Oracle changes the size; the disk, addresses and programs stay as they are. The machine stays stopped until you start it.

- Only a stopped machine can be resized: a running one would be restarted. Oracle is asked to refuse if it runs after all.
- A bigger size is refused if all machines, with this one running, would then cost more than `maxPerDay`.
- Only the processor types of the create page can be resized.
- Right after the change, a start may be refused for a minute, until Oracle's list shows the new size and so the right price.

This has been tried with a simulated account only.

## Delete a machine

Choose **Delete…** beside a running or stopped machine, choose what happens to its disk, and type its name. The next page asks once more; only then it is deleted, for good.

A disk that you keep goes on costing money: the page lists it under **Drives**, marked as attached to nothing, and counts it. Delete it in the Oracle console under boot volumes. Data drives attached to the machine are always kept, too. This has been tried with a simulated account only.

## Remote Desktop

"Remote Desktop" beside a Windows machine shows its private address, the SSH tunnel command to run on your own computer, and the address to connect to. Port 3389 needs no opening to the internet, only to this server: the network's firewall rules must allow TCP 3389 from its private address.

At every poll, the monitor tries that port on the running Windows machines' private addresses, without sending anything. The list then says "Windows is starting", "Ready for Remote Desktop" or, after 20 minutes, "No answer on port 3389".

"Show the initial password" asks Oracle for the password the machine was made with. It is shown once per click and never saved or logged; the log says only that it was shown. Windows wants a new one at the first login, and Oracle doesn't know that one. This hasn't been tried with a real machine yet.

## Watch projects

The page can also show how far any number of projects are: tasks done per milestone, what is next, branches that aren't merged, and the newest commits. It reads their Git repositories and never changes them.

A timer runs `cloudmon fetch` every 5 minutes. It keeps a clone of each project and writes a report; the page reads only the report. To add a project:

1. Install `git`, and once, the timer:

   ```bash
   sudo install -m 644 deploy/cloudmon-fetch.service deploy/cloudmon-fetch.timer /etc/systemd/system/
   sudo systemctl daemon-reload
   sudo systemctl enable --now cloudmon-fetch.timer
   ```

2. For a private repository, make a key that can only read this one, and add its `.pub` file at the Git host (at GitHub: the repository's Settings, "Deploy keys", without write access). The host's own key goes into `known_hosts` beside it; compare its fingerprint with the one the host publishes:

   ```bash
   sudo -u cloudmon mkdir -p -m 700 /etc/cloudmon/projects
   sudo -u cloudmon ssh-keygen -t ed25519 -N '' -C cloudmon -f /etc/cloudmon/projects/my-app
   ssh-keyscan -t ed25519 github.com | sudo -u cloudmon tee -a /etc/cloudmon/projects/known_hosts | ssh-keygen -lf -
   ```

3. Add it to `config.json`, then restart `cloudmon`:

   ```json
   "projects": [
     { "name": "My app", "url": "git@github.com:me/my-app.git", "key": "projects/my-app" }
   ]
   ```

| Setting | Meaning |
| --- | --- |
| `name` | as the page shows it |
| `url` | `https://`, `ssh://` or `git@host:` address, or the path of a local repository |
| `key` | SSH key file; not needed for a public `https://` address |
| `branch` | `main` by default |
| `tasks` | folder with one Markdown file per task, also in folders inside it; `.task` by default |
| `progress` | file whose text under a "Next" heading is shown; `PROGRESS.md` by default |

A task file starts like this. Epics (`type: epic`) and `dropped` tasks aren't counted. A project without task files still shows its commits and branches.

```yaml
---
id: T021
title: What it is about
milestone: v0.1
status: open       # open, in-progress, blocked, needs-discussion, done or dropped
priority: high     # optional
---
```

## Automatic stop

The monitor can stop machines on which nothing runs, without asking. It does so only for the machines that you name in `config.json`; restart `cloudmon` after a change:

```json
"autoStop": [
  { "machine": "build-pc", "afterMinutes": 15, "activity": "/run/activity/build-pc.json" }
]
```

| Setting | Meaning |
| --- | --- |
| `machine` | its name, as in the list |
| `afterMinutes` | how long it must be idle, 5 to 1440 |
| `activity` | a file that says whether something runs on the machine; the user `cloudmon` must be able to read it |

**The monitor doesn't look into the machine.** A program of yours must write the activity file at least every 5 minutes, best to a temporary file that it then renames:

```json
{ "checked": "2026-12-24T12:00:00Z", "busy": false, "why": "no job is waiting" }
```

- A missing, broken or old file means that it isn't known, and so the machine stays on. The page says so.
- The monitor looks at the file once a minute. Your program should say "busy" also for a job that ended less than two minutes ago, or short jobs can be missed.
- The idle time counts anew after every "busy" that it sees, after a start of the machine and after a restart of the monitor.
- **Keep on** on the page holds a machine for 4 or 12 hours. Press it when you work on the machine yourself: unless your program reports that, nothing else does.
- The system is asked to shut down, as with the **Stop** button. Work that begins in the last minute may be cut off.
- It never starts, creates, resizes or deletes anything, and never stops the machine it runs on. The action log says "by itself" and why.

This has been tried with a simulated account only.

## News

Other programs can leave short news for a page of its own, such as a finished test run or something you have to do. Set `newsFile` to a file that the monitor's user can read; the program adds one JSON object a line at its end:

```bash
jq -nc --arg text "The tests are done: the build machine can be stopped" \
  '{time: (now | todate), text: $text, todo: true, id: "build-machine"}' >> /var/lib/my-news/news.jsonl
```

| Field | Meaning |
| --- | --- |
| `time` | when, in UTC; needed |
| `text` | plain text, at most 300 characters |
| `todo` | true: you have to do something |
| `id` | optional; a later line with the same `id` takes this one's place, and one without a `text` only ends it |
| `pictures` | optional; names of PNG or JPEG files, such as `["dashboard.png"]`, at most 20 |

**News** at the top of the machine list opens it, and shows how many things are to be done. The page has the whole history, the newest first, 50 messages a page. Replaced and ended ones stay, as no longer current.

**Pictures**, such as screenshots, are read from the folder `pictures` beside the news file, which the monitor's user must be able to read. Copy a file there first, then add the message. The page shows them small, and a click opens one in full. They need the login, like every page.

- A picture's name has only letters, digits, `.`, `_` and `-`, and ends in `.png` or `.jpg`; dashes are shown as spaces. Links aren't followed, and files over 10 MB aren't shown.
- A message that was replaced has only the links to its pictures. Use a new name for a new picture: one of the same name changes in older messages too. Nothing deletes old ones.

Good to know:

- News never starts or stops anything, and nobody is told: the page must be opened. The first page reloads itself every 30 seconds.
- The monitor never changes the file. It reads the last 8 MB, tens of thousands of messages; delete the oldest lines yourself if it ever gets longer.

## Runs

A run is work of an agreed length that another program does, such as a sprint of agents. If that program notes its runs in a file, the page shows how long the current one still has and whether it waits, and lists the earlier ones. Set `runsFile` to a JSON file that the monitor's user can read:

```json
{"runs": [{
  "name": "Night 1", "plannedStart": "2026-01-05T22:00:00Z", "plannedEnd": "2026-01-06T06:00:00Z",
  "start": "2026-01-05T22:04:00Z", "end": "2026-01-06T04:30:00Z", "why": "nothing was left to do",
  "waits": [{"from": "2026-01-06T01:00:00Z", "to": "2026-01-06T02:30:00Z", "for": "an answer"}],
  "merged": 4, "bugsFound": 2, "bugsFixed": 3, "questions": 1, "questionsOpen": 0, "costUSD": 1.8
}]}
```

- Only `name` and `start` are needed. Without `end` the run goes on; a last wait without `to` means that it waits now.
- A number that is left out is shown as not known. The costs are what that program says, not this monitor's own count.
- A run whose times can't be, such as waits that overlap, is left out, and the page says so.
- Write the file anew beside the old one and rename it, so that nobody reads half of it. It may have 1 MB.
- The page never starts or stops anything, and doesn't end a run whose time is over: it says since when it should have ended.

## Total budget

For a fixed sum that must last. Add it to `config.json`, then restart `cloudmon`:

```json
"budget": { "total": 100, "warnAt": 70, "finishAt": 90, "usedBefore": 0 }
```

| Setting | Meaning |
| --- | --- |
| `total` | all that may be used, in USD |
| `warnAt` | from here on the page warns |
| `finishAt` | from here on it says to start nothing new |
| `usedBefore` | what was used before the monitor first ran, from Oracle's bill |

The page shows what is used, what is left, and how many days that lasts at the present cost per 24 h. Deleted machines stay in the sum.

- **It only warns.** No machine is stopped or refused because of it, and it can't be seen without opening the page.
- The sum is the same estimate as the costs in the list. Data drives and boot disks that were kept without their machine are in it, also while machines are off. Backups of disks and tax are missing: compare it with Oracle's bill now and then, and leave some room.
- "At least" means that some time had no known price, that a machine or drive disappeared while the monitor was off, that a drive was made and deleted between two looks, or that a boot disk was without its machine already when the monitor first saw it.
- A drive that is older than the monitor counts from the monitor's first look; what it cost before belongs into `usedBefore`.
- When the drives can't be read, the page says so, and nothing is started, created or made bigger: the limit per day couldn't be checked.

## Settings

`config.json`; relative paths start at its folder.

| Setting | Meaning |
| --- | --- |
| `listen` | loopback address and port |
| `ociConfig`, `ociProfile` | OCI CLI configuration file and profile |
| `compartments` | compartment OCIDs; empty means the root compartment. New machines go into the first one. Compartments inside them aren't searched |
| `pollSeconds` | 15 to 3600 |
| `stateFile` | hours and costs so far |
| `passwordFile` | the password's hash |
| `actionLog` | every change and its result, one JSON object a line |
| `maxPerDay` | highest cost per 24 h of all machines and drives together, in USD; 20 by default |
| `autoStop` | see [Automatic stop](#automatic-stop); none by default |
| `freeMachines` | names of machines in Oracle's Always Free tier. They and their boot disks count as free, also for the time before. A machine whose size costs money is counted all the same, and the page says so |
| `newsFile` | see [News](#news); none by default |
| `runsFile` | see [Runs](#runs); none by default |
| `budget` | see [Total budget](#total-budget); none by default |
| `thisInstance` | `auto` asks Oracle's metadata service which machine this is; `none` when it isn't one of Oracle's; or an OCID |
| `sshHost` | how your computer reaches this server, such as `user@server`, for the tunnel command; optional |
| `projects`, `projectsDir` | see [Watch projects](#watch-projects); the folder is for clones and reports, `projects` beside `stateFile` by default |
| `prices` | replaces the built-in prices, see `internal/monitor/prices.go` |

Costs are estimates from Oracle's list prices of 2026-12-10, counted since the monitor first saw a machine, without free allowances, backups of disks or tax.

## License

GPL-3.0, see [LICENSE](LICENSE).
