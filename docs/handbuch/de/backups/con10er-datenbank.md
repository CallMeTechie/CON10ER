---
title: Die CON10ER-Datenbank sichern
summary: Die eingebaute Quelle „CON10ER-Datenbank“ sichert Benutzer, Stacks, Einstellungen und Audit-Log im laufenden Betrieb auf ein beliebiges Ziel, auf Wunsch auch vor jedem Update.
order: 40
related: [backups/ziele, backups/wiederherstellen#datenbank, betrieb/sicherung, betrieb/update]
open_in: /backups
open_in_label: Backups
keywords: [con10er-datenbank, datenbank, sqlite, postgresql, pg_dump, vacuum into, eingebaut, vor update, selbst sichern]
updated: 0.2.0
questions: Wie sichere ich die CON10ER-Datenbank auf eine Storage Box? | Was ist mit secret.key?
---

In der Datenbank steckt alles, was du in CON10ER eingerichtet hast: Benutzer, Rollen, Stacks mit Revisionen, Einstellungen und das Audit-Log. Die eingebaute Quelle **CON10ER-Datenbank** sichert sie wie jede andere Quelle.

## Datenbank-Sicherung einrichten {#einrichten}

1. Lege ein Ziel an, am besten außer Haus, zum Beispiel per SFTP. Siehe [SFTP-Ziel einrichten](hb:backups/ziele#sftp).
2. Lege eine Richtlinie an und wähle als Quelle **CON10ER-Datenbank**.
3. Hake **Auch automatisch vor jedem Update von CON10ER sichern** an.
4. Lege einen Zeitplan an, etwa täglich.

Die Richtlinie erscheint in der Liste als **Eingebaut**. Die eingebaute Richtlinie lässt sich jederzeit auf ein anderes Ziel umstellen.

## Wie gesichert wird {#methode}

- **SQLite:** Online-Backup mit `VACUUM INTO`. Der Server läuft dabei weiter.
- **PostgreSQL:** `pg_dump` im Custom-Format in einem kurzlebigen Hilfscontainer.

Die Kopie geht direkt in den restic-Container und wird danach gelöscht. Snapshots tragen Tags wie `db:sqlite`, `schema:<version>` und den Anlass (`schedule`, `manual`, `update`).

## Der Hauptschlüssel {#schluessel}

`secret.key` wird bewusst **nicht** mitgesichert. Mit ihm sind Secrets, Passwörter und Schlüssel in der Datenbank verschlüsselt. Datenbank und Schlüssel zusammen ergäben alles im Klartext.

> [!ACHTUNG]
> Bewahre `secret.key` (oder den Wert von `CON10ER_SECRET_KEY`) getrennt auf, etwa in einem Passwort-Manager. Ohne ihn sind alle verschlüsselten Werte nach einer Wiederherstellung unlesbar.

Wie du zurückspielst, steht unter [Datenbank wiederherstellen](hb:backups/wiederherstellen#datenbank).
