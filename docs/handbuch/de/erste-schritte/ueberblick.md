---
title: Was ist CON10ER?
summary: CON10ER verwaltet Container, Stacks und Hosts in einer Weboberfläche – vom Homeserver bis zur Firma. Hier lernst du die wichtigsten Begriffe kennen.
order: 10
runtimes: [docker, podman, swarm, kubernetes]
related: [erste-schritte/installation, erste-schritte/erster-stack, stacks/was-ist-ein-stack, glossar/begriffe#container]
open_in: /
open_in_label: Dashboard
keywords: [einführung, überblick, start, dashboard, homelab, homeserver]
updated: 0.7.2
questions: Was kann CON10ER alles? | Womit fange ich am besten an? | Warum sehe ich keine Kubernetes-Funktionen? | Wo ist Podman in CON10ER?
---

CON10ER ist eine Weboberfläche für deine Container. Du siehst auf einen Blick, was auf deinen Servern läuft, startest und stoppst Anwendungen, spielst Updates ein und sicherst deine Daten. Du musst dafür keine Befehle auswendig kennen.

## Die wichtigsten Begriffe {#begriffe}

- **Host** (auch *Umgebung*): ein Server mit Docker oder Podman, ein Docker-Swarm oder ein Kubernetes-Cluster, den CON10ER verwaltet. Der Server, auf dem CON10ER selbst läuft, ist von Anfang an dabei. Er heißt `local` und ist mit „dieser Server“ markiert. Auf dem Homeserver ist das meist dein einziger Host, siehe [Dieser Server](hb:hosts/docker).
- **Container:** ein laufendes Programm in seiner eigenen, abgeschotteten Umgebung, zum Beispiel ein Webserver oder eine Datenbank.
- **Image:** die Vorlage, aus der ein Container entsteht, etwa `nginx:1.27`.
- **Stack:** eine Anwendung aus einem oder mehreren Containern, beschrieben in einer `compose.yaml`.
- **Volume:** ein Speicherbereich für Daten, der einen Neustart oder ein Update des Containers überlebt.

Alle Begriffe findest du im [Glossar](hb:glossar/begriffe).

## Was CON10ER für dich erledigt {#funktionen}

- **Container und Stacks** anlegen, starten, stoppen, aktualisieren und zurückrollen.
- **Mehrere Hosts** unter **Hosts → Host hinzufügen** anbinden: Docker über einen kleinen Agenten ohne offene Ports oder per Docker-TCP mit TLS, außerdem [Podman](hb:hosts/podman), [Docker Swarm](hb:hosts/swarm) und [Kubernetes](hb:hosts/kubernetes).
- **Backups** von Volumes, Bind-Mounts und der eigenen Datenbank mit restic.
- **Schwachstellen** in Images finden und unsichere Deploys warnen oder blockieren.
- **Benutzer & Rollen** mit Rollen, zweitem Faktor, Single Sign-on und Audit-Log regeln.
- **KI-Assistent** im Chat oder über MCP, der Änderungen vorschlägt, die du freigibst.

## Die Navigation richtet sich nach dem Host {#navigation-je-host}

Links oben wählst du unter **Umgebung** den Host, mit dem du gerade arbeitest. Die Navigation zeigt dann nur die Seiten, die zu dieser Art von Host passen:

| Host | Seiten in der Navigation |
|---|---|
| Docker | Container, Stacks, Images, Netzwerke, Volumes, Domains, Apps |
| Podman | dieselben Seiten wie bei Docker. Am Host stehen das Badge **Podman** und bei Bedarf „rootless“. |
| Docker Swarm | Services, Stacks, Nodes, Netzwerke sowie Configs & Secrets statt Container und Images |
| Kubernetes | Workloads, Pods, Services & Ingress, ConfigMaps & Secrets und Nodes statt Container und Stacks |

Backups, Schwachstellen, Monitoring und Zeitpläne gibt es bei jedem Host.

> [!HINWEIS]
> **Du siehst keine Kubernetes-Seiten?** Dann ist noch kein Cluster angebunden oder links ein anderer Host gewählt. Ein frisch installiertes CON10ER kennt nur `local`, einen Docker-Host. Einen Cluster bindest du unter **Hosts → Host hinzufügen → Kubernetes** an, siehe [Kubernetes-Cluster anbinden](hb:hosts/kubernetes). Danach wählst du ihn links unter **Umgebung** aus.

> [!HINWEIS]
> **Wo ist Podman?** Podman hat kein eigenes Menü, weil CON10ER es über seine Docker-kompatible Schnittstelle genauso verwaltet wie Docker. Wie du einen Podman-Rechner anbindest (Agent, Socket oder TCP mit TLS), steht unter [Podman](hb:hosts/podman).

## So findest du dich zurecht {#orientierung}

Links ist die Navigation. Oben findest du die Suche (Strg+K bzw. ⌘K), mit der du Seiten, Container, Stacks und Handbuch-Artikel findest. Die Taste **?** öffnet auf jeder Seite die passende Hilfe aus diesem Handbuch.

> [!TIPP]
> Neu hier? Lies [Installation](hb:erste-schritte/installation), dann [Erste Anmeldung](hb:erste-schritte/erste-anmeldung) und lege [deinen ersten Stack](hb:erste-schritte/erster-stack) an. Das dauert zusammen keine 15 Minuten.
