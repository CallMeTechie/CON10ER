---
title: Host terminal
summary: A secured shell directly on an agent host – off by default, only with activation, its own permission and a fresh second factor.
order: 60
related: [hosts/agent, zugriff/zwei-faktor, zugriff/audit-log]
keywords: [host terminal, host shell, ssh, nsenter, root, maintenance]
updated: 0.2.0
---

Sometimes you need a shell on the server itself. The **host terminal** opens one in the browser, without SSH. Because it is that powerful, it is secured several times.

## Requirements {#voraussetzungen}

All four must be met:

1. The agent runs with `CON10ER_AGENT_HOST_SHELL=true`.
2. An administrator switches on the host terminal for the environment.
3. You have the permission `host:shell` through a role binding for exactly this environment. No built-in role contains it.
4. You confirmed your second factor within the last five minutes.

The local environment has no host terminal.

## Work safely {#sicherheit}

- Create your own maintenance user on the host and set `CON10ER_AGENT_HOST_SHELL_USER` instead of working as root.
- Every session is always recorded and appears with start and end in the audit log.
- Sessions end after a maximum duration and when idle.
