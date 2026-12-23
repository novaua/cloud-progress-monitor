# Cloud progress monitor

A tiny web page that shows the machines of an Oracle Cloud account: state, size, private address, hours running and estimated cost. One Go binary without dependencies, made to run on the smallest instance.

- **Read only.** Its Oracle client can only send GET requests.
- **Local only.** It listens on a loopback address and refuses any other. You reach it through SSH.
- **Not an Oracle product**, and not connected with Oracle.

Planned: the progress of setup tasks on each machine, and Remote Desktop details.

## Build

Go 1.27 or later:

```bash
go build ./cmd/cloudmon
go test ./...
```

On a machine with 1 GB of RAM, use `GOFLAGS=-p=1`. The first build takes some minutes.

## Set up

1. In Oracle Cloud, make a user of its own for the monitor, in a group that may only read, and give it an API key:

   ```text
   Allow group <group> to read instance-family in compartment <compartment>
   Allow group <group> to read virtual-network-family in compartment <compartment>
   Allow group <group> to read volume-family in compartment <compartment>
   ```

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
   sudo -u cloudmon cloudmon set-password
   sudo systemctl daemon-reload
   sudo systemctl enable --now cloudmon
   ```

## Open the page

From your own computer:

```bash
ssh -L 8780:127.0.0.1:8780 <user>@<server>
```

Then open <http://127.0.0.1:8780>.

## Settings

`config.json`; relative paths start at its folder.

| Setting | Meaning |
| --- | --- |
| `listen` | loopback address and port |
| `ociConfig`, `ociProfile` | OCI CLI configuration file and profile |
| `compartments` | compartment OCIDs; empty means the root compartment. Compartments inside them aren't searched |
| `pollSeconds` | 15 to 3600 |
| `stateFile` | hours and costs so far |
| `passwordFile` | the password's hash |
| `prices` | replaces the built-in prices, see `internal/monitor/prices.go` |

Costs are estimates from Oracle's list prices of 2026-12-10, counted since the monitor first saw a machine, without free allowances, tax or extra volumes.

## License

GPL-3.0, see [LICENSE](LICENSE).
