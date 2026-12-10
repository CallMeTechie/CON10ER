---
title: Docker over TCP
summary: Connect Docker hosts directly over TCP with TLS, without an agent. Coming with version 0.2.0.
order: 40
runtimes: [docker]
related: [hosts/agent, hosts/podman]
keywords: [docker tcp, tls, 2376, without agent, dockerd, remote api]
status: planned
updated: 0.2.0
---

Some servers already expose the Docker API over TCP with TLS (port 2376). CON10ER will be able to talk to such hosts directly, without you starting an agent there.

## What is planned {#geplant}

- Connection through `tcp://host:2376` with a client certificate.
- Verifying the server certificate with your own CA.
- All features as on a host with an agent, except the host terminal.

> [!WARNING]
> Never expose the Docker API without TLS. Whoever reaches it has root rights on the host.

This article will be completed together with the feature.
