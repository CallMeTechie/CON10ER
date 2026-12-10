---
title: Update
summary: CON10ER sicher aktualisieren – mit Sicherung vorher, automatischen Migrationen und Agenten in derselben Version.
order: 50
related: [backups/con10er-datenbank, betrieb/sicherung, hosts/agent]
keywords: [update, upgrade, aktualisieren, migration, neue version, downgrade, agent aktualisieren, backup vor update]
updated: 0.2.0
questions: Wie aktualisiere ich CON10ER? | Kann ich auf die alte Version zurück?
---

Neue Versionen bringen Funktionen und Sicherheitskorrekturen. Ein Update dauert meist eine Minute.

## Backup vor einem Update {#backup-vor-update}

Vor jedem Server-Update kann CON10ER automatisch ein Backup der eigenen Datenbank anlegen. Lege dafür vorher ein Ziel an, etwa per SFTP, und eine Richtlinie mit der Quelle **CON10ER-Datenbank** und der Option **Auch automatisch vor jedem Update von CON10ER sichern**, siehe [CON10ER-Datenbank sichern](hb:backups/con10er-datenbank).

> [!ACHTUNG]
> Es gibt kein Downgrade. Zurück geht es nur mit der Sicherung vom Stand **vor** dem Update.

## Update mit Docker Compose {#compose}

1. Lies im Changelog, was sich ändert.
2. Sichere Datenbank und Datenvolume.
3. Setze die neue Version und starte neu:

```bash Terminal
cd /opt/con10er
sed -i 's/^CON10ER_VERSION=.*/CON10ER_VERSION=0.2.0/' .env
docker compose pull
docker compose up -d
```

Die Datenbank wird beim Start automatisch migriert. Im Log siehst du `applied migration` und `database ready`.

## Agenten nachziehen {#agenten}

Server und Agenten sollten dieselbe Version haben. Auf jedem Host startest du den Agenten mit dem neuen Image neu. Volume und Einstellungen bleiben, ein neues Token ist nicht nötig.

## Wenn etwas schiefgeht {#probleme}

- `database schema is newer than this release supports`: Es läuft eine ältere Version als zuletzt. Starte die neue Version oder spiele die Sicherung zurück.
- `secret key: …`: `secret.key` fehlt oder `CON10ER_SECRET_KEY` ist falsch. Stelle den ursprünglichen Schlüssel wieder her.
