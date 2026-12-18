---
title: Configuration
summary: You configure CON10ER with CON10ER_* environment variables. Here are the most important ones; the full list is in docs/konfiguration.md.
order: 20
related: [betrieb/installation, betrieb/reverse-proxy, betrieb/haertung]
open_in: /settings
open_in_label: Settings
keywords: [configuration, environment variable, env, CON10ER_PUBLIC_URL, CON10ER_LISTEN, data dir, settings]
updated: 0.4.3
---

Almost everything about the server you set with **environment variables**, for example in the `.env` next to the Compose file. What the server offers in the interface (sign-in, certificates, registries, AI connection, updates, license) you set under **Settings › Server**; only operators see that part. Users are managed under **Settings › Tenant › Users & roles**, your own account under **Settings › Personal**.

## The most important variables {#wichtig}

| Variable | Default | Meaning |
|---|---|---|
| `CON10ER_PUBLIC_URL` | – | address at which browsers and agents reach CON10ER |
| `CON10ER_LISTEN` | `:8080` | address of the HTTP server |
| `CON10ER_DATA_DIR` | `/data` in the image | data directory |
| `CON10ER_DB_DRIVER` | `sqlite` | `sqlite` or `postgres` |
| `CON10ER_SECRET_KEY` | – | master key; without it `secret.key` is created |
| `CON10ER_TRUSTED_PROXIES` | – | addresses of reverse proxies |
| `CON10ER_LOCAL_DOCKER` | `true` | connect the local Docker as environment `local` |
| `CON10ER_STACKS_HOST_DIR` | `/opt/con10er/stacks` | where relative paths in stacks point to |
| `CON10ER_LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error` |

## Outgoing connections {#netz}

To protect your home network, CON10ER blocks targets in private networks for Git, notifications, sign-in providers, registries, backups and the model provider. You allow them per area with `CON10ER_<AREA>_ALLOW_PRIVATE=true` or single hosts with `CON10ER_<AREA>_ALLOW_HOSTS`, for example `CON10ER_GIT_ALLOW_PRIVATE=true` for a Gitea in the LAN.

## The full list {#referenz}

All variables with formats and limits are in [docs/konfiguration.md](https://github.com/CallMeTechie/CON10ER/blob/main/docs/konfiguration.md).
