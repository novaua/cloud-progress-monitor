# Cloud progress monitor

A tiny control panel for the machines of an Oracle Cloud account: see them with their state, hours and estimated cost, start and stop them, create new ones with the price shown first, and get what a Remote Desktop login needs. One Go binary without dependencies, made to run on the smallest instance.

- **Asks first.** Every change shows what it does to the cost per 24 h, and is sent once: a double click or a lost answer doesn't make two machines.
- **A cost limit** (`maxPerDay`): it doesn't start or create anything that takes all machines together over it. Machines started elsewhere aren't stopped by it.
- **Doesn't stop the machine it runs on**, and can't delete anything.
- **Local only.** It listens on a loopback address and refuses any other. You reach it through SSH.
- **Not an Oracle product**, and not connected with Oracle.

So far it creates Windows Server machines only. Planned: delete, the progress of a project and of setup tasks, automatic stop.

## Build

Go 1.27 or later:

```bash
go build ./cmd/cloudmon
go test ./...
```

On a machine with 1 GB of RAM, use `GOFLAGS=-p=1`. The first build takes some minutes.

GitHub runs the tests, `.github/checks.sh` (format, vet, no dependencies, no keys or account IDs in any commit, the program starts) and `govulncheck` on every push. It installs nothing anywhere.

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

## Remote Desktop

"Remote Desktop" beside a Windows machine shows its private address, the SSH tunnel command to run on your own computer, and the address to connect to. Port 3389 needs no opening to the internet, only to this server: the network's firewall rules must allow TCP 3389 from its private address.

"Show the initial password" asks Oracle for the password the machine was made with. It is shown once per click and never saved or logged; the log says only that it was shown. Windows wants a new one at the first login, and Oracle doesn't know that one. This hasn't been tried with a real machine yet.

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
| `maxPerDay` | highest cost per 24 h of all machines together, in USD; 20 by default |
| `thisInstance` | `auto` asks Oracle's metadata service which machine this is; `none` when it isn't one of Oracle's; or an OCID |
| `sshHost` | how your computer reaches this server, such as `user@server`, for the tunnel command; optional |
| `prices` | replaces the built-in prices, see `internal/monitor/prices.go` |

Costs are estimates from Oracle's list prices of 2026-12-10, counted since the monitor first saw a machine, without free allowances, tax or extra volumes.

## License

GPL-3.0, see [LICENSE](LICENSE).
