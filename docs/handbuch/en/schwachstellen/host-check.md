---
title: Host check
summary: Checks Docker hosts against the CIS Docker Benchmark 1.6 – with over 100 checks, a result in percent and concrete fixes.
order: 63
runtimes: [docker]
related: [schwachstellen/scanner-module, hosts/agent, betrieb/haertung]
open_in: /scans?tab=host
open_in_label: Vulnerabilities › Host
keywords: [host check, cis, cis docker benchmark, daemon.json, no-new-privileges, live-restore, icc, userns-remap, audit rules, host hardening]
updated: 0.12.0
questions: How securely is my Docker host set up? | What does the host check check? | Does CON10ER change my daemon.json?
---

The **host check** checks a Docker host against the recommendations of the **CIS Docker Benchmark 1.6** (CON10ER's own implementation). It is a [scanner module](hb:schwachstellen/scanner-module).

## How it checks {#wie}

- **Docker API:** settings of the daemon (live restore, storage driver, security options, registries) and all running containers (privileged, capabilities, mounts, ports, limits, namespaces …).
- **Short-lived check container:** like the scanners, CON10ER starts a small container (`busybox`, pinned) with the host's file system **read-only** at `/host` and the host's process namespace. It reads owners and modes of the Docker files, `/etc/docker/daemon.json`, the audit rules, the partitions and the command line of `dockerd` – and removes itself afterwards.

Agents with `CON10ER_AGENT_DENY_PRIVILEGED=true` do not allow the check container.

## Result {#ergebnis}

Each check is **passed**, **warning** (check manually), **failed**, **note** or **not applicable** (e.g. Swarm without Swarm). The result in percent is the share of passed checks among passed, warned and failed ones. The checks are grouped by the seven sections of the benchmark; the change since the last check is shown next to it.

Add a **weekly** schedule under [Settings › Tenant › Scanner](app:/settings/tenant/scanning?tab=schedule); every run counts like a check by hand.

Above the findings you see the **assessment**: critical open items mean “Act now”, high ones “Fix soon”, otherwise “Nothing to do”. Exceptions do not count. With an AI connection, the AI explains the result; it only gets the rule, the general title, the severity and the count, no names of hosts or containers. More under [Assessment](hb:schwachstellen/scans#einordnung).

## Fixes {#korrektur}

Many findings name the matching line for `/etc/docker/daemon.json` (e.g. `"no-new-privileges": true`). Changes on the host are made by a person: CON10ER does not change daemon.json itself. **Plan with the assistant** has instructions written for you. Without live restore all containers restart when the daemon restarts – plan a maintenance window.

## Limits {#grenzen}

- Some recommendations cannot be checked automatically (hardened host, origin of images); they appear as notes.
- Containers of CON10ER itself that need the Docker socket (agent) do not count for 5.31.
