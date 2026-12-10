---
title: Wie Backups in CON10ER funktionieren
summary: CON10ER sichert Volumes, Bind-Mounts, Stacks und seine eigene Datenbank mit restic – verschlüsselt, dedupliziert und direkt vom Host zum Ziel.
order: 10
runtimes: [docker]
related: [backups/ziele, backups/richtlinien, backups/wiederherstellen, backups/con10er-datenbank]
open_in: /backups
open_in_label: Backups
keywords: [backup, sicherung, restic, snapshot, verschlüsselt, ziel, richtlinie, 3-2-1]
updated: 0.2.0
questions: Wie sichere ich meine Daten am einfachsten? | Wohin sollte ich meine Backups speichern?
---

Backups bestehen in CON10ER aus zwei Teilen: einem **Ziel**, wohin gesichert wird, und einer **Richtlinie**, was wann gesichert wird. Jede Sicherung ergibt einen **Snapshot**.

![Eine Richtlinie sichert Volumes, Bind-Mounts oder die Datenbank eines Hosts mit restic direkt auf das Ziel.](backup-de.svg)

## restic macht die Arbeit {#restic}

Für jede Sicherung startet CON10ER auf dem Host einen kurzlebigen Container mit **restic**. Er bindet die Daten nur lesend ein und schreibt sie direkt zum Ziel. Die Daten gehen also nicht über den CON10ER-Server.

- **Verschlüsselt:** Ohne das restic-Passwort kann niemand die Backups lesen, auch nicht der Anbieter des Ziels.
- **Dedupliziert:** Unveränderte Daten werden nur einmal gespeichert. Tägliche Backups brauchen so wenig Platz.
- **Snapshots:** Jeder Stand lässt sich einzeln durchsuchen und wiederherstellen.

## In drei Schritten zum ersten Backup {#start}

1. Lege ein **Ziel** an, zum Beispiel eine SFTP-Storage-Box oder ein S3-Bucket. Siehe [Backup-Ziele](hb:backups/ziele).
2. Lege eine **Richtlinie** an: Host, Ziel, Quellen und Aufbewahrung. Siehe [Richtlinien](hb:backups/richtlinien).
3. Lege unter **Zeitpläne** einen Zeitplan vom Typ Backup an, etwa täglich um 02:30. Oder klicke auf **Jetzt sichern**.

[In CON10ER öffnen: Backups](app:/backups)

> [!TIPP]
> Denk an die 3-2-1-Regel: drei Kopien, zwei verschiedene Speicher, eine davon außer Haus. Ein Verzeichnis auf demselben Server schützt nicht vor einem Plattenausfall.

## Die Backups-Seite {#seite}

Oben stehen Kennzahlen: Anzahl der Richtlinien, Ergebnisse der letzten 24 Stunden und die Belegung der Ziele. Darunter findest du die Reiter **Richtlinien**, **Ziele** und **Snapshots**.

## Rechte {#rechte}

`backup:read` zeigt alles an, `backup:run` startet Sicherungen, `backup:manage` verwaltet Richtlinien (und global die Ziele), `backup:restore` stellt wieder her. Der KI-Assistent darf lesen und Sicherungen starten.
