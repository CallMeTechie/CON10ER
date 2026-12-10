---
title: Backup-Richtlinien
summary: Eine Richtlinie legt fest, was von welchem Host auf welches Ziel gesichert wird, wie lange Snapshots bleiben und welche Hooks vorher und nachher laufen.
order: 30
runtimes: [docker]
related: [backups/ziele, backups/con10er-datenbank, stacks/volumes-und-bind-mounts, betrieb/zeitplaene]
open_in: /backups
open_in_label: Backups
keywords: [richtlinie, policy, quellen, volumes, bind-mounts, stacks, aufbewahrung, retention, hooks, pg_dump, zeitplan]
updated: 0.2.0
---

Eine **Richtlinie** verbindet einen Host mit einem Ziel und sagt, was gesichert wird.

## Richtlinie anlegen {#anlegen}

1. Klicke unter **Backups** auf **+ Richtlinie anlegen**.
2. Wähle Name, **Host** und **Ziel**. Der Host lässt sich später nicht ändern.
3. Wähle die **Quellen** (siehe unten).
4. Lege die **Aufbewahrung** fest.
5. Optional: Hooks, zusätzliche Tags und Ausschlüsse.
6. Lege unter **Zeitpläne** einen Zeitplan vom Typ Backup für die Richtlinie an.

## Quellen {#quellen}

- **Volumes:** einzelne Volumes des Hosts.
- **Stacks:** alle benannten Volumes eines Stacks plus seine Compose-Datei.
- **Bind-Mounts:** Verzeichnisse und Dateien, die Container eines Stacks vom Host einbinden. Du wählst sie einzeln aus.
- **CON10ER-Datenbank:** die eigene Datenbank, siehe [CON10ER-Datenbank sichern](hb:backups/con10er-datenbank). Sie ist dann die einzige Quelle der Richtlinie.

Volumes werden nur lesend eingebunden. Im Snapshot liegen sie unter `/data/<volume>`.

## Aufbewahrung {#aufbewahrung}

Du bestimmst, wie viele Snapshots bleiben: die **letzten** n, **stündliche**, **tägliche**, **wöchentliche**, **monatliche**, **jährliche** oder **alle innerhalb** einer Dauer wie `30d`. Ältere werden nach jeder Sicherung entfernt. Mit „prune“ gibt restic den Speicher auch sofort frei, das dauert länger.

> [!TIPP]
> Ein guter Start: 7 tägliche, 4 wöchentliche und 6 monatliche Snapshots.

## Hooks {#hooks}

Hooks laufen vor oder nach der Sicherung, in der angegebenen Reihenfolge:

- **Befehl ausführen** in einem laufenden Container, etwa `pg_dump` für eine konsistente Datenbank-Kopie.
- **Container stoppen** und **Container starten**.

Schlägt ein Vorher-Hook fehl, wird nicht gesichert. Nachher-Hooks laufen immer, und gestoppte Container werden immer wieder gestartet, auch bei Fehlern.
