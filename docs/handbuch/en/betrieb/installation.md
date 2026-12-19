---
title: Installation in detail
summary: Single host with SQLite, running with PostgreSQL or without containers using systemd – and how to check that everything runs.
order: 10
runtimes: [docker]
related: [erste-schritte/installation, betrieb/konfiguration, betrieb/reverse-proxy, betrieb/sicherung]
keywords: [installation, postgresql, sqlite, systemd, binary, compose, image, ghcr, healthz, readyz]
updated: 0.2.0
---

To get started, the [quick installation](hb:erste-schritte/installation) is enough. Here are the variants for long-term operation.

## Images {#images}

| Image | Content |
|---|---|
| `ghcr.io/callmetechie/con10er` | server with web interface and `docker-compose`, runs as non-root |
| `ghcr.io/callmetechie/con10er-agent` | agent for more hosts |

Use a fixed version like `0.2.0` in production. All images are signed, see `docs/release-verifizierung.md` in the repository.

## With PostgreSQL {#postgresql}

For larger installations or a centrally backed-up database set:

```bash .env
CON10ER_DB_DRIVER=postgres
CON10ER_DB_DSN=postgres://con10er:secret@db:5432/con10er?sslmode=disable
```

Even with PostgreSQL the server needs its data volume: it holds `secret.key`, the internal CA and terminal recordings. If the database runs on another machine, use `sslmode=verify-full`.

> [!NOTE]
> Several server instances on the same database are not supported.

## Without containers (systemd) {#systemd}

Every release contains signed binaries for `linux/amd64` and `linux/arm64`. Create a user `con10er` in the group `docker`, set `CON10ER_DATA_DIR`, `CON10ER_LISTEN` and `CON10ER_PUBLIC_URL` in a systemd unit and start `/usr/local/bin/con10er-server`. For stacks, `docker-compose` (v2) must be installed.

## Check {#pruefen}

- `curl -fsS http://127.0.0.1:8080/healthz` answers `ok`: the process is alive.
- `curl -fsS http://127.0.0.1:8080/readyz` answers `ok`: the database is reachable and, with CON10ER Edge as the entrance, the routes are active and the container is attached to the stacks' networks (at most 60 seconds after the start; until then `edge starting`).
- `docker inspect --format '{{.State.Health.Status}}' con10er` shows `healthy`.
