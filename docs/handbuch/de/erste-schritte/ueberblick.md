---
title: Was ist CON10ER?
summary: CON10ER verwaltet Container, Stacks und Hosts in einer Weboberfläche – vom Homeserver bis zur Firma. Hier lernst du die wichtigsten Begriffe kennen.
order: 10
runtimes: [docker, podman, swarm, kubernetes]
related: [erste-schritte/installation, erste-schritte/erster-stack, stacks/was-ist-ein-stack, glossar/begriffe#container]
open_in: /
open_in_label: Dashboard
keywords: [einführung, überblick, start, dashboard, homelab, homeserver]
updated: 0.2.0
questions: Was kann CON10ER alles? | Womit fange ich am besten an?
---

CON10ER ist eine Weboberfläche für deine Container. Du siehst auf einen Blick, was auf deinen Servern läuft, startest und stoppst Anwendungen, spielst Updates ein und sicherst deine Daten. Du musst dafür keine Befehle auswendig kennen.

## Die wichtigsten Begriffe {#begriffe}

- **Host** (auch *Umgebung*): ein Server mit Docker oder Podman, den CON10ER verwaltet. Der Server, auf dem CON10ER selbst läuft, ist von Anfang an dabei. Er heißt `local` und ist mit „dieser Server“ markiert. Auf dem Homeserver ist das meist dein einziger Host, siehe [Dieser Server](hb:hosts/docker).
- **Container:** ein laufendes Programm in seiner eigenen, abgeschotteten Umgebung, zum Beispiel ein Webserver oder eine Datenbank.
- **Image:** die Vorlage, aus der ein Container entsteht, etwa `nginx:1.27`.
- **Stack:** eine Anwendung aus einem oder mehreren Containern, beschrieben in einer `compose.yaml`.
- **Volume:** ein Speicherbereich für Daten, der einen Neustart oder ein Update des Containers überlebt.

Alle Begriffe findest du im [Glossar](hb:glossar/begriffe).

## Was CON10ER für dich erledigt {#funktionen}

- **Container und Stacks** anlegen, starten, stoppen, aktualisieren und zurückrollen.
- **Mehrere Hosts** unter **Hosts → Host hinzufügen** anbinden: über einen kleinen Agenten ohne offene Ports, per Docker-TCP mit TLS oder mit Podman.
- **Backups** von Volumes, Bind-Mounts und der eigenen Datenbank mit restic.
- **Schwachstellen** in Images finden und unsichere Deploys warnen oder blockieren.
- **Benutzer & Rollen** mit Rollen, zweitem Faktor, Single Sign-on und Audit-Log regeln.
- **KI-Assistent** im Chat oder über MCP, der Änderungen vorschlägt, die du freigibst.

## So findest du dich zurecht {#orientierung}

Links ist die Navigation. Oben findest du die Suche (Strg+K bzw. ⌘K), mit der du Seiten, Container, Stacks und Handbuch-Artikel findest. Die Taste **?** öffnet auf jeder Seite die passende Hilfe aus diesem Handbuch.

> [!TIPP]
> Neu hier? Lies [Installation](hb:erste-schritte/installation), dann [Erste Anmeldung](hb:erste-schritte/erste-anmeldung) und lege [deinen ersten Stack](hb:erste-schritte/erster-stack) an. Das dauert zusammen keine 15 Minuten.
