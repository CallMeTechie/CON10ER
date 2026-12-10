---
title: Wiederherstellen
summary: Snapshots durchsuchen und Daten in ein neues Volume oder zurück ins ursprüngliche Volume holen – und die CON10ER-Datenbank Schritt für Schritt zurückspielen.
order: 50
runtimes: [docker]
related: [backups/grundlagen, backups/con10er-datenbank, betrieb/sicherung]
open_in: /backups?tab=snapshots
open_in_label: Backups › Snapshots
keywords: [wiederherstellen, restore, snapshot, zurückspielen, volume, in place, datenbank zurückspielen]
updated: 0.2.0
questions: Wie hole ich eine einzelne Datei aus einem Backup zurück? | Wie spiele ich die Datenbank zurück?
---

Unter **Backups › Snapshots** siehst du alle Stände eines Ziels. Du kannst jeden Snapshot durchsuchen und ganz oder teilweise wiederherstellen.

## Volume wiederherstellen {#volume}

1. Wähle den Snapshot und klicke auf **Wiederherstellen**.
2. Wähle das **Verzeichnis im Snapshot**, etwa `/data/db-data`.
3. Wähle als Ziel **In ein neues Volume** (sicher, bestehende Daten bleiben unberührt) oder **Zurück in das Volume** (überschreibt).
4. Optional: Beschränke auf einzelne Pfade und lass Container, die das Volume nutzen, währenddessen stoppen.
5. Klicke auf **Wiederherstellen**.

> [!TIPP]
> Stell zuerst in ein neues Volume wieder her und prüfe den Inhalt im Datei-Browser. Erst wenn alles stimmt, tauschst du das Volume im Stack aus.

> [!ACHTUNG]
> Beim Zurückschreiben in das ursprüngliche Volume werden Dateien durch den Stand des Snapshots ersetzt. Neuere Änderungen an diesen Dateien gehen verloren.

## Datenbank wiederherstellen {#datenbank}

CON10ER ersetzt seine eigene laufende Datenbank nie selbst. Für Snapshots der CON10ER-Datenbank zeigt die Oberfläche stattdessen eine Anleitung mit Befehlen für deine Installation (Container, Binary oder systemd):

1. Server stoppen.
2. Snapshot in das Datenverzeichnis zurückholen (SQLite) oder den Dump mit `pg_restore` einspielen (PostgreSQL).
3. Server starten. Migrationen laufen automatisch.
4. Anmelden und im Audit-Log die Integrität der Hash-Kette prüfen.

Das Passwort des Ziels steht nicht in den Befehlen. Setze es vorher als `RESTIC_PASSWORD`. Für SFTP-Ziele binden die Befehle `~/.ssh` ein.
