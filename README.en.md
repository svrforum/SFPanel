<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="banner-dark.png" />
    <img src="banner.png" alt="SFPanel" width="518" />
  </picture>
</p>

# SFPanel

<p align="center"><a href="README.md">한국어</a> · <strong>English</strong></p>

<p align="center">
  <a href="https://github.com/svrforum/SFPanel/releases"><img src="https://img.shields.io/github/v/release/svrforum/SFPanel?sort=semver" alt="Release" /></a>
  <a href="https://github.com/svrforum/SFPanel/actions/workflows/ci.yml"><img src="https://github.com/svrforum/SFPanel/actions/workflows/ci.yml/badge.svg" alt="CI" /></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-AGPL--3.0-blue" alt="License: AGPL-3.0" /></a>
</p>

A panel for looking after a few Linux servers at home or in a small office, from a browser or a phone. Made for one person running their own machines.

- **It tells you.** When a container stops, a disk fills up or a server drops off, it sends a Telegram message. Open the panel and that list is the first screen.
- **It takes you back to your work.** Terminals and Claude Code, Codex and Gemini CLI sessions keep running on the server after you close the browser. Start on the PC, carry on from the phone.
- **You see a change before you make it.** Docker stacks, files, services, disks and the firewall are edited on screen. A stack shows what will differ before it is deployed, and can go back to its previous images after an update.

## Install

Tested on Ubuntu 24.04 and 26.04; also used on Debian and [Proxmox VE 8 and 9](#proxmox-ve). x86_64 or arm64, root required. Docker is optional.

```bash
curl -fsSL https://raw.githubusercontent.com/svrforum/SFPanel/main/scripts/install.sh | sudo bash
```

1. On a device in the same network, open the address printed at the end (`https://<server IP>:3628`). For a rented server, use the `ssh -L` command printed with it.
2. The browser warns about the certificate, because the panel made its own. Choose **Advanced → Proceed**. **Settings › HTTPS Certificate** shows how to make the warning go away.
3. Create the admin account, then turn on alerts and two-factor sign-in under **Recommended** on Home. A server you will add to another SFPanel needs no account ([see below](#adding-a-new-server-to-a-cluster)).

The panel runs as root. Keep it inside your home network or a VPN, not open to the Internet. To remove it, run the same command with `-s -- uninstall` at the end.

## Screens

| Home | Terminal · AI coding sessions |
|:---:|:---:|
| <img src="docs/images/dashboard.png" alt="Home: what to look at, and the sessions waiting for you" width="480" /> | <img src="docs/images/terminal.png" alt="Terminal and AI coding sessions" width="480" /> |
| **Docker** | **App Store** |
| <img src="docs/images/docker.png" alt="Docker containers" width="480" /> | <img src="docs/images/appstore.png" alt="App Store" width="480" /> |
| **Servers** | **Phone** |
| <img src="docs/images/cluster.png" alt="The list of servers" width="480" /> | <img src="docs/images/mobile.png" alt="Home on a phone" width="200" /> |

<sub>Shown with the Korean UI; English is built in and follows the browser language.</sub>

## What it does

- **Home** — what needs you on every server, and the terminal sessions that wait for an answer. Put aside what you know about; get the rest by Telegram, Discord or a webhook, with no rules to write.
- **Terminal** — shells and AI CLIs as tmux sessions. They outlive a restart of the panel, and a phone has a row of Ctrl, Esc and arrow keys.
- **Docker** — Compose stacks, containers, images, volumes, networks, an app store of some 90 apps, and moving a stack to another server.
- **The server** — services, processes, scheduled tasks, packages, files, logs, disks (partitions, LVM, RAID, network drives, S.M.A.R.T.), networks with WireGuard and Tailscale, the firewall (ufw, Fail2ban, Docker's ports).
- **Several servers** — pick one from any page, run a task on many at once, update them one after another. See [Cluster](#cluster).
- **A way back** — daily backups, updates that put the old version back when the new one does not start, a trash, a guard against locking yourself out.
- **Anywhere** — Korean and English, phone screens, an [Android app](#android-app), a [desktop app](#desktop-app-tauri).

**Ctrl+K** finds a page, a server, a session or a stack by its name. Every feature in detail, and how it is built: [docs/specs/tech-features.md](docs/specs/tech-features.md).

## Installing, in detail

What the install script does:

- Installs the binary to `/usr/local/bin/sfpanel` after checking its SHA-256 checksum
- Creates `/etc/sfpanel/config.yaml` (32-byte random JWT secret, mode 0600)
- Registers a systemd unit (`Restart=always`, `MemoryHigh=1G`, `TasksMax=4096`)
- Configures logrotate (`/etc/logrotate.d/sfpanel`, 7 daily files)
- Snapshots the database on an upgrade (`sfpanel.db.bak-<ts>`, last 3 kept)

A fresh install serves HTTPS only, with a certificate of its own, and sends a request that came by `http://` to `https://`. Panels installed earlier and upgraded keep their config, and with it `http://`. If a proxy in front (Caddy, nginx, Cloudflare Tunnel) serves HTTPS, set `server.tls.enabled: false`.

The first account can be made only from the same local network or the server itself. To see whether it is up (`/etc/sfpanel` is readable by root only): `sudo curl --cacert /etc/sfpanel/tls/ca.crt https://localhost:3628/api/v1/health`

It is made for distributions with systemd and apt. RHEL/Fedora, Arch and others are untested.

### Proxmox VE

SFPanel can run on a Proxmox VE 8 or 9 host itself. It manages the host's operating system — services, processes, disks, packages, logs, files, the terminal — and leaves the hypervisor to Proxmox: it does not manage VMs, containers, Proxmox storage or Proxmox firewall rules, and it refuses the changes that would break them.

- **Run as root, without `sudo`.** Proxmox VE has no sudo; root is its administrator. Leave `sudo` out of the commands in this README:
  ```bash
  curl -fsSL https://raw.githubusercontent.com/svrforum/SFPanel/main/scripts/install.sh | bash
  ```
  The cluster token page and `sfpanel cluster token` give the join command without sudo as well.
- **Firewall.** The host's packet filter belongs to the Proxmox firewall, so neither the installer nor the panel turns ufw on there: next to it, ufw cuts the web UI on 8006, the cluster and the guest consoles. While the datacenter firewall is on, the host drops 3628 until a rule allows it — **Datacenter → Firewall → Add**, or under `[RULES]` in `/etc/pve/firewall/cluster.fw`:
  ```
  IN ACCEPT -source <trusted-cidr> -p tcp -dport 3628
  IN ACCEPT -source <sfpanel-node-ips> -p tcp -dport 3628:3630
  ```
  The second rule is for an SFPanel cluster. The installer prints both when it finds the firewall on.
- **Read-only there:** the **network** (the bridges every guest hangs off are edited in the Proxmox UI, `:8006` → node → System → Network) and the **firewall** (the Proxmox firewall's state is shown in place of the ufw controls).
- **Refused or guarded there:**
  - **Docker** — installing it on the host is refused: it changes forwarding and bridge filtering under every guest, and Proxmox recommends running it in a VM. A Docker that is already installed is managed as usual.
  - **Services** — the units the node cannot lose (corosync, pve-cluster, watchdog-mux, the Proxmox firewall, networking) cannot be stopped or disabled; the other Proxmox services ask you to type their name first.
  - **Processes** — a VM's process cannot be signalled; shut the VM down with `qm shutdown <vmid>`.
  - **Disks** — guest volumes (zvols, guest LVs, a disk a VM has open) and boot partitions are refused.
- **Done the Proxmox way:** **Upgrade All** runs `dist-upgrade`, as Proxmox requires, and the enterprise repository without a subscription is a warning rather than a failure; System Tuning leaves bridge filtering, IP forwarding and conntrack to Proxmox.

### Manual installation

When there's no systemd or you'd rather not use the install script:

```bash
# 1. Download the binary from GitHub Releases
ARCH=$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/')
VERSION=$(curl -fsSL https://api.github.com/repos/svrforum/SFPanel/releases/latest \
  | grep '"tag_name"' | sed -E 's/.*"v([^"]+)".*/\1/')
curl -fsSL "https://github.com/svrforum/SFPanel/releases/download/v${VERSION}/sfpanel_${VERSION}_linux_${ARCH}.tar.gz" \
  | sudo tar -xzC /usr/local/bin/

# 2. Directories + permissions
sudo install -d -m 700 /etc/sfpanel /var/lib/sfpanel
sudo install -d -m 755 /var/log/sfpanel

# 3. Write a minimal config.yaml (the JWT secret MUST be unique)
sudo tee /etc/sfpanel/config.yaml > /dev/null <<EOF
server:
  host: "0.0.0.0"
  port: 3628
database:
  path: "/var/lib/sfpanel/sfpanel.db"
auth:
  jwt_secret: "$(openssl rand -hex 32)"
  token_expiry: "24h"
EOF
sudo chmod 600 /etc/sfpanel/config.yaml

# 4. Run
sudo /usr/local/bin/sfpanel /etc/sfpanel/config.yaml
```

> In a manual install, handlers like cluster leave/disband and panel update exit the process on purpose, expecting a supervisor to restart it. Write a systemd unit alongside it where possible, or switch to the install script.

## Configuration

`/etc/sfpanel/config.yaml`:

```yaml
server:
  host: "0.0.0.0"
  port: 3628                     # default: 3628 panel, 3629 cluster gRPC, 3630 Raft
  tls:
    enabled: true                # default on fresh installs — own CA issues and renews the certificate (/etc/sfpanel/tls)

database:
  path: "/var/lib/sfpanel/sfpanel.db"

auth:
  jwt_secret: "random-secret-key"   # auto-generated by the install script
  token_expiry: "24h"

docker:
  socket: "unix:///var/run/docker.sock"

log:
  level: "info"                  # debug, info, warn, error
  file: "/var/log/sfpanel/sfpanel.log"

cluster:
  enabled: false
  name: ""
  node_id: ""
  node_name: ""
  grpc_port: 3629                # Raft transport is automatically grpc_port + 1 (3630)
  data_dir: "/var/lib/sfpanel/cluster"
  cert_dir: "/etc/sfpanel/cluster"
  advertise_address: ""
  raft_tls: false
```

Environment variable overrides:

| Variable | Description | Default |
|------|------|--------|
| `SFPANEL_PORT` | Server port | 3628 |
| `SFPANEL_JWT_SECRET` | JWT signing secret | config.yaml |
| `SFPANEL_DB_PATH` | SQLite DB path | config.yaml |
| `SFPANEL_LOG_LEVEL` | Log level (`debug`/`info`/`warn`/`error`) | `info` |
| `GOMAXPROCS` | Go concurrent core count | 2 (homeserver default) |
| `GOGC` | Go GC trigger ratio (%) | 50 (memory saving) |

> On an 8-core+ cluster host with heavy cluster fanout, raising `GOMAXPROCS=4` or `GOMAXPROCS=8` helps. Add `Environment="GOMAXPROCS=4"` to the `[Service]` section of the systemd unit, then `systemctl daemon-reload && systemctl restart sfpanel`.

## CLI commands

```bash
sfpanel                           # run with the default config.yaml
sfpanel /path/to/config.yaml      # run with a specified config file
sfpanel version                   # version info
sfpanel update                    # update to the latest version from GitHub
sfpanel reset                     # reset the database (re-run the setup wizard)
sfpanel reset-password            # set a new password when the old one is forgotten (root, on a manager)
sfpanel help                      # help
```

### Cluster CLI

```bash
sfpanel cluster init [--name NAME] [--advertise IP]   # initialize a cluster
sfpanel cluster token [--ttl DURATION] [--agent]       # generate a join token (prints the join command to run; --agent for an agent)
sfpanel cluster join ADDR:PORT TOKEN --ca FINGERPRINT [--advertise IP]  # join a cluster (ADDR = the leader, PORT = 3629, FINGERPRINT = the CA fingerprint on the token page)
sfpanel cluster status                                 # check cluster status
sfpanel cluster list                                   # list nodes
sfpanel cluster remove NODE_ID [--force]               # remove a node (--force: one of the last two voters, leaving a lone voter)
sfpanel cluster leave [--force]                        # leave the cluster (--force: even when the managers left could not form a quorum)
sfpanel cluster leader-transfer NODE_ID                # hand leadership to another node
sfpanel cluster reissue-cert                           # reissue this node's certificate
```

All cluster commands support the `--config PATH` option (default: `/etc/sfpanel/config.yaml`).

### Agent CLI

An agent is a server the cluster manages without making it a member of Raft: it does not vote, has no login, accounts or web UI, and is managed from a manager's panel by selecting the node. On a manager, `sudo sfpanel cluster token --agent` prints the commands below with the leader address, token and CA fingerprint filled in.

```bash
sfpanel agent join ADDR:PORT TOKEN --ca FINGERPRINT [--advertise IP] [--name NAME]  # join as an agent (ADDR = the leader, PORT = 3629)
sfpanel agent status                                   # show the managers, leader, certificate and panel
sfpanel agent reset --yes                              # make it a standalone panel again (without --yes, only lists what it would do)

# New server — install and join as an agent in one line
curl -fsSL https://raw.githubusercontent.com/svrforum/SFPanel/main/scripts/install.sh | sudo bash -s -- --agent <leader-ip>:3629 <token> --ca <ca-fingerprint> [--name <name>]
```

Upgrade every manager to the latest release before adding agents. On an agent, `sfpanel cluster` commands refuse to run. Ports, the removal steps and why an agent's panel serves HTTPS are in "Agents" in [docs/specs/cluster-ops.md](docs/specs/cluster-ops.md#agents).

## Service management

```bash
sudo systemctl status sfpanel    # check status
sudo systemctl restart sfpanel   # restart
sudo systemctl stop sfpanel      # stop
sudo journalctl -u sfpanel -f    # live logs
```

## Upgrading

```bash
# Option 1: web UI
# Settings › Updates & Backups → Update

# Option 2: CLI
sudo sfpanel update

# Option 3: re-run the install script (auto-detects an upgrade)
curl -fsSL https://raw.githubusercontent.com/svrforum/SFPanel/main/scripts/install.sh | sudo bash
```

### Integrity verification

Each release runs two verification stages:

1. **Sigstore cosign keyless OIDC** — verifies the Sigstore bundle (`checksums.txt.sigstore.json`, preferred by v0.56+) or the legacy pair (`checksums.txt.sig` + `checksums.txt.pem`) against the GitHub Actions OIDC identity (v0.13.0+ releases)
2. **SHA-256 checksum** — matches the binary archive hash against the verified `checksums.txt`

A downgrade attempt to an old release without cosign material is rejected (`release.IsForwardUpdate`), falling back to SHA-256 only.

### Automatic DB snapshot

Right before an upgrade (after the service stops for the install script, just before the binary swap for the CLI), a snapshot is auto-created as `sfpanel.db.bak-<YYYYmmdd-HHMMSS>`. The last 3 are kept and older ones removed. To roll back when a migration regression keeps the panel from booting:

```bash
sudo systemctl stop sfpanel
sudo cp /var/lib/sfpanel/sfpanel.db.bak-<timestamp> /var/lib/sfpanel/sfpanel.db
sudo systemctl start sfpanel
```

### Rolling upgrade in a cluster

Restarting multiple nodes at once can cause a **15–20 second leader re-election delay** due to the mTLS handshake + Raft pre-vote flow. For zero-downtime upgrades, do one node at a time with at least 10 seconds between them. Or press **Update** under **All servers › Nodes**, which takes the servers one after another.

## Backup / restore

Under **Settings › Updates & Backups**. A new panel backs itself up daily and keeps the latest seven in `/var/lib/sfpanel/backups`. Before a restore, the present state is backed up first.

What the backup includes:
- `sfpanel.db` — admin account (+ TOTP), settings, Compose project metadata, custom log sources, audit log, metrics history, alert rules/channels/history
- `config.yaml` — server port, JWT secret, DB path, Docker socket, cluster config
- `compose/*` — Docker Compose project files (docker-compose.yml, .env)

> Docker data (volumes, images, containers) is not included in the backup.

## Android app

The Android 8.0+ client combines native server connections and coding tools with the server's full web interface. It provides Shift/Ctrl/Alt keys, scrollback controls, multiline prompt composition, and output reading/search, with large touch targets, system font scaling, TalkBack labels, and Korean/English localization.

See the [Android guide](android/README.md) for build instructions and validation scope. Download the signed APK (`SFPanel-Android-*.apk`) from the [latest release](https://github.com/svrforum/SFPanel/releases/latest). Pushing an `android-v*` tag automatically tests, signs, verifies, and publishes the Android release, and attaches the same APK to the latest server release.

## Desktop app (Tauri)

Separate from the server binary, **Windows / macOS / Linux desktop apps** ship in the same release. The app is a simple WebView wrapper — it doesn't run a server of its own; you enter the address of an already-running SFPanel instance (`http://<server-IP>:3628`) and it opens that panel in a desktop window. There's no feature difference from a browser tab; it's handy when you want a separate window, or OS-native notifications/shortcuts.

Assets on the [Releases page](https://github.com/svrforum/SFPanel/releases/latest):

| OS | Asset | Note |
|----|------|------|
| Windows | `SFPanel_<ver>_x64_en-US.msi` | Standard MSI install |
| Windows | `SFPanel_<ver>_x64-setup.exe` | NSIS install wizard |
| Windows | `SFPanel_portable_windows_amd64.exe` | Portable (no install) |
| macOS | `SFPanel_<ver>_aarch64.dmg` | Apple Silicon (M1/M2/M3) |
| Linux | `SFPanel_<ver>_amd64.deb` | Debian/Ubuntu |
| Linux | `SFPanel-<ver>-1.x86_64.rpm` | RHEL/Fedora |
| Linux | `SFPanel_<ver>_amd64.AppImage` | Distro-agnostic (chmod +x then run) |

**Opening it on macOS for the first time:** the app is not notarized by Apple, so the first launch of an app installed from the downloaded dmg says it "is damaged and can't be opened". The file is not damaged. Move the app to Applications, run this once in Terminal and open it again. A fresh install from a new dmg may need it again.

```bash
xattr -cr /Applications/SFPanel.app
```

The desktop app is released on the **same version line as the server** (v0.13.5+; earlier desktop builds were a separate `0.6.x` line). When a new version lands on the release page, the app detects it automatically and shows an update dialog (ed25519 signature verification, `tauri-plugin-updater`). Update in place — no manual reinstall.

## Cluster

SFPanel supports a multi-node cluster built on the HashiCorp Raft consensus algorithm.

### Features

- **Automatic leader election** — a new leader is elected automatically if the leader fails
- **mTLS communication** — node-to-node gRPC uses auto-issued CA certificates
- **Token-based join** — nodes authenticate with time-limited HMAC-signed tokens
- **Zero-restart lifecycle** — creating/joining a cluster activates immediately, no service restart
- **Config sync** — JWT secret and admin account sync automatically across all managers (agents get neither)
- **API proxy** — API requests on non-leader nodes are relayed to the leader automatically
- **WebSocket relay** — connect to remote-node terminals and logs over a relay
- **Metric sharing** — each node's CPU, memory, disk and container metrics aggregate into the cluster overview
- **Cluster update** — update SFPanel across the whole cluster in rolling/simultaneous mode (SSE progress streaming). Startable from any node; the leader finishes the run even if the node you are connected to restarts

### Adding a new server to a cluster

**Before you start** — on every node:

- **Same version.** A new server installs the latest release. If the existing nodes are behind, update them first (Settings › Updates & Backups, or `sudo sfpanel update`). The join does not check versions.
- **Ports.** Nodes talk to each other on TCP **3628** (panel), **3629** (gRPC) and **3630** (Raft), in **both directions**. With ufw, on each node, for each other node: `sudo ufw allow from <other-node-ip> to any port 3628:3630 proto tcp`. On Proxmox VE, allow them in the Proxmox firewall instead ([see above](#proxmox-ve)).
- **Addresses that reach each other.** Put the nodes on one LAN or a VPN such as Tailscale. Joining hands the cluster's JWT secret and admin account to the new server, so keep it off the public Internet.
- **Clock sync.** Keep NTP (`systemd-timesyncd`) on; token expiry and certificate checks depend on it.

**From the CLI:**

```bash
# Existing node — create the cluster first if there is none yet
sudo sfpanel cluster init --name my-cluster --advertise <existing-node-ip>
sudo sfpanel cluster token      # prints the line to paste on the new server, leader address and token filled in

# New server — install and join in one line (no setup wizard needed)
curl -fsSL https://raw.githubusercontent.com/svrforum/SFPanel/main/scripts/install.sh | sudo bash && sudo sfpanel cluster join <leader-ip>:3629 <token> --ca <ca-fingerprint>

# Check — done when the new node shows follower / online within a minute
sudo sfpanel cluster list
```

On a server without sudo (Proxmox VE), run the same commands as root and leave `sudo` out; `sfpanel cluster token` prints the join command both ways.

**From the web UI:** if there is no cluster yet, create one under **All servers › Cluster**. Then **All servers › Nodes › Add server** shows the one line to paste on the new server: it installs and joins, and no account has to be made there.

**What joining changes:**

- The new server's local admin account **becomes the cluster admin account** (name, password, 2FA). From then on you sign in with the same account on every node.
- The new node joins without a vote and is promoted to voter once the leader hears from it, usually within a minute.
- **Node count:** Raft needs a majority alive to elect a leader. **A two-node cluster has no leader while either node is down**, so token creation, node removal, account changes and cluster updates stop (each node's local management keeps working). For fault tolerance, run **three or more**.

**Troubleshooting:**

| Symptom | What to do |
|---------|------------|
| `cannot reach leader …:3629` | Check the path from the new server to the leader's 3629 (firewall, address) |
| `not the cluster leader` | Run it against the leader — the address `sfpanel cluster token` printed is the leader's |
| `token has already been used` / `expired` / `does not exist` | Create a new token on the leader. Tokens live only on the node that made them, so a leader change invalidates old ones |
| The join succeeded but the new node stays offline | The leader cannot reach the new server's 3629/3630. Open them and it gets promoted |
| `found duplicate address in configuration` | An earlier attempt left a node behind on the leader. Find it with `sudo sfpanel cluster list`, `sudo sfpanel cluster remove <node-id>`, then retry with a new token |
| After a reboot the Cluster page says "This node's cluster service did not start" | The cluster failed to start and the node is running on its own. `sudo systemctl restart sfpanel`, and read `journalctl -u sfpanel` for the cause |

Creating/joining a cluster activates immediately **without a service restart**, from both the web UI and the CLI (zero-restart, `JoinEngine` PreFlight → Execute pipeline). Leaving/disbanding does require a service restart and works safely under the `Restart=always` systemd unit installed by `scripts/install.sh` (the leave/disband handlers deliberately `os.Exit` to trigger a supervisor restart).

### TLS certificate lifetimes / rotation

| Item | Lifetime | Rotation method |
|------|------|-----------|
| Cluster CA | 10 years | Coordinated restart (all nodes trust the new CA simultaneously) |
| Node cert | 5 years | `sudo sfpanel cluster reissue-cert` (no restart, takes effect ≤1 min) |

### Quorum-loss recovery (peers.json)

When a hardware failure or permanent node loss drops surviving voters below quorum so a normal membership change is impossible:

```bash
# Write /var/lib/sfpanel/cluster/peers.json on a surviving node:
sudo tee /var/lib/sfpanel/cluster/peers.json > /dev/null <<EOF
[
  {"id":"<node-uuid-1>","address":"<ip-1>:3630","non_voter":false},
  {"id":"<node-uuid-2>","address":"<ip-2>:3630","non_voter":false}
]
EOF
sudo systemctl restart sfpanel
```

On boot, Raft detects the file, rewrites the local configuration via `RecoverCluster()`, and renames it to `peers.info` so it isn't re-applied on the next boot. The record of a node you left out stays in the node list: remove it on the leader with `sudo sfpanel cluster remove <node-id>` (a record the Raft configuration no longer holds passes the quorum check). For normal node removal, use `sudo sfpanel cluster remove <node-id>` too.

peers.json is also used — beyond quorum loss — for **changing the Raft transport port on a live cluster** (moving `grpc_port` makes the Raft port follow as `grpc_port + 1`, so the peer addresses baked into the existing membership must be rewritten to the new port). Both can break membership if done wrong, so follow the "Port migration on a live cluster" procedure in [docs/specs/cluster-partition-runbook.md](docs/specs/cluster-partition-runbook.md).

## Uninstall

```bash
curl -fsSL https://raw.githubusercontent.com/svrforum/SFPanel/main/scripts/install.sh | sudo bash -s -- uninstall
```

This removes only the binary and service. Config (`/etc/sfpanel`) and data (`/var/lib/sfpanel`) are preserved; to remove everything, also run:

```bash
sudo rm -rf /etc/sfpanel /var/lib/sfpanel /var/log/sfpanel
```

## Development and API

Building, testing and the code conventions are in [CONTRIBUTING.md](CONTRIBUTING.md); the endpoints and how to authenticate in [docs/specs/api-spec.md](docs/specs/api-spec.md) and [docs/specs/websocket-spec.md](docs/specs/websocket-spec.md).

## Documentation

| Document | Contents |
|------|------|
| [docs/specs/tech-features.md](docs/specs/tech-features.md) | Full feature detail + tech stack |
| [docs/specs/api-spec.md](docs/specs/api-spec.md) | Complete REST/SSE endpoints + request/response schemas |
| [docs/specs/websocket-spec.md](docs/specs/websocket-spec.md) | 8 WebSocket + 15+ SSE message schemas + cluster relay |
| [docs/specs/db-schema.md](docs/specs/db-schema.md) | SQLite 19 tables + retention policy + migrations |
| [docs/specs/frontend-spec.md](docs/specs/frontend-spec.md) | Pages/components/routing/state/build |
| [docs/specs/cluster-partition-runbook.md](docs/specs/cluster-partition-runbook.md) | Cluster operator runbook: partition detection/recovery, forced disband, port migration procedure |
| [CHANGELOG.md](CHANGELOG.md) | Release notes |
| [CONTRIBUTING.md](CONTRIBUTING.md) | Contributor guide (build/test, code conventions, PR workflow) |

## Security notes

SFPanel **runs as root** and is a powerful tool that can manage the entire server. Be sure to apply the security measures below.

### What operators must apply themselves

- **2FA strongly recommended** — enable it with a TOTP app (Google Authenticator, etc.) under Settings › Account. If the panel is compromised, the whole server is at risk.
- **Strong password** — at least 12 characters during initial setup
- **Check HTTPS** — fresh installs serve the panel over HTTPS from its own CA (`server.tls.enabled`). On older installs, turn it on or terminate HTTPS with a reverse proxy (Nginx/Caddy/Cloudflare Tunnel etc.). To be rid of the browser's warning, get the certificate from **Settings › HTTPS Certificate** and install it on your devices.
- **Restrict access** — allow 3628/3629/3630 only to trusted IPs/CIDRs via a firewall (UFW; on Proxmox VE, the Proxmox firewall)
- **JWT secret on manual install** — set a unique value with `openssl rand -hex 32` (the install script generates it automatically)

### What the panel/script apply automatically

- **Login protection** — 5 failures blocks the IP for 5 minutes (built-in rate limiting)
- **JWT secret** — 32-byte random, auto-generated + config.yaml 0600 permissions
- **Cluster mTLS** — node-to-node gRPC/Raft traffic auto-encrypted (CA auto-issued)
- **Join token** — time-limited HMAC-signed, single use
- **systemd hardening** — `MemoryHigh=1G`, `TasksMax=4096` (for the unit installed by `scripts/install.sh`). Not `PrivateTmp`: it would keep the disks and network shares the panel mounts from the host and Docker. Not `RestrictSUIDSGID`: apt and dpkg, run by the panel, set the setuid bits of the packages they install, and an older unit has it removed when the panel starts.
- **Sensitive directory permissions** — `/etc/sfpanel/` 0700, `config.yaml` 0600, `/etc/sfpanel/cluster/*.key` 0600, `/var/lib/sfpanel/` 0700

## Sponsor / links

If SFPanel is useful to you, support its development with a cup of coffee. The same sponsor / GitHub links are also at the bottom of the panel sidebar.

[![Buy Me A Coffee](https://img.shields.io/badge/Buy%20Me%20A%20Coffee-FFDD00?style=for-the-badge&logo=buy-me-a-coffee&logoColor=black)](https://buymeacoffee.com/svrforum)
[![GitHub](https://img.shields.io/badge/GitHub-svrforum%2FSFPanel-181717?style=for-the-badge&logo=github)](https://github.com/svrforum/SFPanel)

## License

Copyright © 2026 svrforum

[GNU AGPL-3.0](LICENSE) — you're free to self-host, modify and redistribute, but if you offer a modified version **as a network service** you must also publish its source code (§13). Honest self-hosters have no extra obligation.

> **Commercial / closed-source licensing** — if you want to embed or resell SFPanel without the AGPL terms, a separate commercial license is available. Contact <svrforum.com@gmail.com>.
