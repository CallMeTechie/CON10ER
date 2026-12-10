---
title: Logs and terminal
summary: Read, filter and download live logs and open a shell in the container, recorded for the audit log.
order: 20
runtimes: [docker]
related: [container/container, zugriff/host-terminal, zugriff/audit-log]
open_in: /containers
open_in_label: Containers
keywords: [logs, log, live, filter, terminal, shell, exec, bash, recording]
updated: 0.2.0
---

Logs show you what an application is doing right now. The terminal opens a shell in the container when you want to look yourself.

## Read logs {#logs}

1. Open the container and choose **Logs & terminal**.
2. With **Follow** you see new lines right away.
3. Type a term like `error` into the filter field to see only matching lines.
4. **Download** saves the logs as a file.

Known secret values of stacks are redacted in output for the AI assistant. In your browser you see the logs exactly as the container writes them.

## Open a terminal {#terminal}

In the terminal you choose the **Shell** (automatically bash, otherwise sh, or your own command) and optionally the **User**, for example `root` or `1000`. You need the permission `container:exec` for it.

> [!NOTE]
> Terminal sessions are recorded by default (`CON10ER_TERMINAL_RECORDING`). Whoever has `audit:read` can play them back in the audit log.

## When the container isn't running {#gestoppt}

A terminal is only available in running containers. You can still read the logs of a stopped container, which helps to find the cause.
