# Deployment Guide

`lnk` runs as a native systemd service inside `lnk`, a `small_machines` LXC
container reachable over Tailscale. There is no Docker involved in the
current deployment path — `deploy.sh` cross-compiles the binary on your
machine and ships it over.

## Quick Start

```bash
./deploy.sh deploy
```

This will:
- Sync `cmd/server/templates/` to the container
- Cross-compile a static Linux binary locally (`GOOS=linux GOARCH=amd64 CGO_ENABLED=0`)
- Install/refresh the `lnk.service` systemd unit
- Upload the binary and restart the service

## Why builds happen locally

The container has a hard 512MB memory limit and no swap. Building on-box
(especially with CGO enabled) can peak memory near that limit and wedge the
whole container, requiring a hard reset via `sm`. To avoid that, `lnk` uses
the pure-Go `modernc.org/sqlite` driver (no CGO/gcc needed), and all builds
happen on your machine with the result uploaded as a plain static binary.

## Commands

```bash
./deploy.sh deploy   # Sync templates, cross-compile, upload binary, restart
./deploy.sh build    # Cross-compile and upload binary only (no template sync)
./deploy.sh status   # Show systemd service status
./deploy.sh logs     # Follow service logs (journalctl -f)
./deploy.sh restart  # Restart the service
./deploy.sh stop     # Stop the service
./deploy.sh backup   # Download links.db to ./backups/
```

By default these target `root@lnk` over Tailscale. Override the container
name with `CONTAINER=other-host ./deploy.sh deploy`.

## Environment Variables

Set in `/etc/systemd/system/lnk.service` (managed by `deploy.sh`):

- `PORT` — port to run on (default: `80`)
- `DATA_DIR` — directory for the SQLite database (default: `/root/lnk-data`)

## Data Storage

Links are stored in a SQLite database (`links.db`) inside `DATA_DIR`. The
server uses the pure-Go `modernc.org/sqlite` driver, so the database file is
standard SQLite and portable — no special handling needed to inspect or copy
it directly.

## Development Mode

Run locally without deploying anything:

```bash
PORT=8080 go run -tags server cmd/server/main.go -dev
```

Data is stored in `.crush/links.db` relative to the working directory.

## Backup and Restore

**Backup:**

```bash
./deploy.sh backup
# Saved to backups/links-<timestamp>.db
```

**Restore:**

```bash
scp backups/links-<timestamp>.db root@lnk:/root/lnk-data/links.db
./deploy.sh restart
```

## Troubleshooting

**Check service status and recent logs:**

```bash
./deploy.sh status
./deploy.sh logs
```

**SSH in directly for deeper inspection:**

```bash
ssh root@lnk
journalctl -u lnk -n 200 --no-pager
free -h                    # confirm memory headroom (512MB cap, no swap)
systemctl status tailscaled
```

**Container became unresponsive / needed a forced reset via `sm`:**

This has historically been caused by memory pressure from building on-box.
If it recurs, check `journalctl -b -1` (the boot before the reset) for a
`user.slice` memory peak near the 512MB cap, and confirm nothing is running
a build or other memory-heavy process directly on the container — all
builds should happen locally via `./deploy.sh`.

**Links not showing up / template errors:**

Confirm `cmd/server/templates/` was synced (`./deploy.sh deploy`, not just
`./deploy.sh build`) — `build` only uploads the binary.
