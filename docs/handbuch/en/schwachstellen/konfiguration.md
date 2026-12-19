---
title: Configuration check
summary: Rules for risky settings in compose stacks – privileged, Docker socket, open ports, root, limits – and how the deploy policy treats them.
order: 62
runtimes: [docker]
related: [schwachstellen/scanner-module, schwachstellen/richtlinien, schwachstellen/ausnahmen, stacks/deploy-und-rollback]
open_in: /scans?tab=config
open_in_label: Vulnerabilities › Configuration
keywords: [configuration check, check compose, privileged, docker.sock, docker socket, cap_add, root, memory limit, cpu limit, port 0.0.0.0, latest, network_mode host, healthcheck, read_only]
updated: 0.9.0
questions: Which compose settings are risky? | Why is my deploy blocked because of the configuration? | How do I apply a fix?
---

The **configuration check** reads the compose file the way Docker starts it (`docker compose config`) and checks every service. It is a [scanner module](hb:schwachstellen/scanner-module) and runs on every deploy, by hand and by schedule.

## Rules {#regeln}

| Rule | Severity | Default on deploy |
|---|---|---|
| Privileged mode (`privileged`) | Critical | blocks |
| Docker socket mounted | Critical | blocks |
| Port open on all addresses (`0.0.0.0`, host mode too; 80 and 443 excepted) | High | blocks |
| Host network, host PID or host IPC | High | blocks |
| Additional capabilities (`SYS_ADMIN`, `NET_ADMIN` …) | High | warns |
| Security profile disabled (seccomp, AppArmor) | High | warns |
| Runs as root | Medium | warns |
| No memory/CPU limits | Medium | warns |
| Image without fixed version (`latest`) | Medium | warns |
| No healthcheck | Low | warns |
| Writable root file system | Info | show only |
| Secret in plain text in the environment | High | show only (the secret scan handles it) |

You set the actions per rule in the [scan policy](hb:schwachstellen/richtlinien#module).

## A finding {#befund}

Every finding names stack, service and line in compose.yaml, explains the risk and shows a fix as a line diff. **Apply change** writes a one-line fix (e.g. `"127.0.0.1:3000:3000"`) into the stack's draft; you deploy afterwards. **Let the assistant fix it** hands the finding to the assistant, which turns it into a plan.

An **exception** covers a rule in a stack (optionally only for one service) – with a reason and an end date, see [Exceptions](hb:schwachstellen/ausnahmen#module).

## Limits {#grenzen}

- "Runs as root" and "No healthcheck" take the image into account only when it is on the host.
- The check sees the compose file, not what a container does at runtime.
