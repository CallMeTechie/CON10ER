---
title: Docker-TCP
summary: Docker-Hosts direkt über TCP mit TLS anbinden, ohne Agent. Kommt mit Version 0.2.0.
order: 40
runtimes: [docker]
related: [hosts/agent, hosts/podman]
keywords: [docker tcp, tls, 2376, ohne agent, dockerd, remote api]
status: planned
updated: 0.2.0
---

Manche Server haben die Docker-API bereits per TCP mit TLS freigegeben (Port 2376). CON10ER wird solche Hosts direkt ansprechen können, ohne dass du dort einen Agenten startest.

## Was geplant ist {#geplant}

- Verbindung über `tcp://host:2376` mit Client-Zertifikat.
- Prüfung des Server-Zertifikats mit eigener CA.
- Alle Funktionen wie bei einem Host mit Agent, außer dem Host-Terminal.

> [!ACHTUNG]
> Gib die Docker-API nie ohne TLS frei. Wer sie erreicht, hat Root-Rechte auf dem Host.

Dieser Artikel wird mit der Funktion vervollständigt.
