---
title: Podman
summary: Manage Podman hosts locally, through the agent or over TCP. Coming with version 0.2.0.
order: 30
runtimes: [podman]
related: [hosts/docker, hosts/agent, hosts/docker-tcp]
keywords: [podman, rootless, podman socket, libpod]
status: planned
updated: 0.2.0
---

Podman is an alternative to Docker that runs without a central daemon and often without root. CON10ER will manage Podman hosts just like Docker hosts: locally through the Podman socket, through the agent or directly over TCP.

## What is planned {#geplant}

- Podman locally through the socket, rootless as well.
- Podman through the CON10ER agent.
- Podman over TCP with TLS.
- Containers, stacks, images, volumes, backups and scans as with Docker.

This article will be completed together with the feature.
