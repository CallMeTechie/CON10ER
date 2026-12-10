---
title: Podman
summary: Podman-Hosts lokal, über den Agenten oder per TCP verwalten. Kommt mit Version 0.2.0.
order: 30
runtimes: [podman]
related: [hosts/docker, hosts/agent, hosts/docker-tcp]
keywords: [podman, rootless, podman socket, libpod]
status: planned
updated: 0.2.0
---

Podman ist eine Alternative zu Docker, die ohne zentralen Dienst und gern ohne root läuft. CON10ER wird Podman-Hosts genauso verwalten wie Docker-Hosts: lokal über den Podman-Socket, über den Agenten oder direkt per TCP.

## Was geplant ist {#geplant}

- Podman lokal über den Socket, auch rootless.
- Podman über den CON10ER-Agenten.
- Podman per TCP mit TLS.
- Container, Stacks, Images, Volumes, Backups und Scans wie bei Docker.

Dieser Artikel wird mit der Funktion vervollständigt.
