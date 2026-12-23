---
title: Update
summary: CON10ER sicher aktualisieren – aus der Oberfläche mit geprüfter Signatur und Zurückrollen, oder von Hand; mit Sicherung vorher und Agenten in derselben Version.
order: 50
related: [backups/con10er-datenbank, betrieb/sicherung, hosts/agent]
keywords: [update, upgrade, aktualisieren, selbst-update, signatur, cosign, migration, neue version, downgrade, agent aktualisieren, backup vor update, zurückrollen]
open_in: /settings/server/updates
open_in_label: Updates
updated: 0.11.0
questions: Wie aktualisiere ich CON10ER? | Kann ich auf die alte Version zurück?
---

Neue Versionen bringen Funktionen und Sicherheitskorrekturen. Ein Update dauert meist eine Minute.

## Backup vor einem Update {#backup-vor-update}

Vor jedem Server-Update kann CON10ER automatisch ein Backup der eigenen Datenbank anlegen. Lege dafür vorher ein Ziel an, etwa per SFTP, und eine Richtlinie mit der Quelle **CON10ER-Datenbank** und der Option **Auch automatisch vor jedem Update von CON10ER sichern**, siehe [CON10ER-Datenbank sichern](hb:backups/con10er-datenbank).

> [!ACHTUNG]
> Es gibt kein Downgrade. Zurück geht es nur mit der Sicherung vom Stand **vor** dem Update.

## Aus der Oberfläche {#oberflaeche}

Unter **Einstellungen › Server › Updates** (Recht `system:update`) zeigt CON10ER die installierte und die neueste Version mit den Neuerungen aus dem Changelog. [In CON10ER öffnen: Updates](app:/settings/server/updates)

- **Jetzt prüfen** fragt sofort bei GitHub nach; sonst prüft CON10ER täglich. Den **Kanal** (Stabil oder Vorabversionen) und **Bei neuer Version benachrichtigen** stellst du darunter ein.
- Vor jeder Installation prüft CON10ER die **Signatur** des Releases (cosign). Ohne gültige Signatur bleibt **Jetzt aktualisieren** gesperrt.
- **Jetzt aktualisieren** legt auf Wunsch vorher ein Backup der Datenbank an, lädt die neue Version und startet neu. Im Container ersetzt ein kurzlebiger Hilfscontainer den Server mit gleicher Konfiguration; startet die neue Version nicht sauber, **rollt er zurück**. Als Binary oder systemd-Dienst wird die Datei atomar ersetzt.
- Die Seite lädt sich nach dem Neustart selbst neu; jeder Lauf steht im Verlauf und im Audit-Log.

Der KI-Assistent kann ein Update ebenfalls vorschlagen. Es ist ein Plan mit hohem Risiko und läuft erst, wenn Menschen ihn freigeben.

## Update mit Docker Compose {#compose}

Ohne Docker-Socket im Server-Container oder wenn du lieber selbst aktualisierst:

1. Lies im Changelog, was sich ändert.
2. Sichere Datenbank und Datenvolume.
3. Setze die neue Version und starte neu:

```bash Terminal
cd /opt/con10er
sed -i 's/^CON10ER_VERSION=.*/CON10ER_VERSION=0.2.0/' .env
docker compose pull
docker compose up -d
```

Die Datenbank wird beim Start automatisch migriert. Im Log siehst du `applied migration` und `database ready`. Damit ein späteres `docker compose up` nach einem Update aus der Oberfläche nicht die alte Version startet, passe auch dann `CON10ER_VERSION` an.

Hast du mit dem [Installationsskript](hb:erste-schritte/installation#skript) installiert, erledigt ein erneuter Aufruf Schritt 3: `curl -fsSL https://con10er.com/install.sh | sh` zeigt installierte und neue Version und aktualisiert nach deiner Bestätigung (`--yes` ohne Rückfrage, `--version vX.Y.Z` für eine bestimmte Version). Es prüft die Prüfsumme der neuen `compose.yaml`, behält die alte als `compose.yaml.bak` und setzt `CON10ER_VERSION` auch nach einem Update aus der Oberfläche richtig. Hast du `compose.yaml` von Hand geändert, bleibt sie unverändert und die neue Fassung liegt als `compose.yaml.new` daneben. Docker-Netze ändert ein Update nicht; könnte CON10ER ein Netz mit IPv6 gebrauchen, nennt das Skript den Befehl dafür (`--ipv6`, siehe [IPv6](hb:domains/edge#ipv6)).

## Agenten nachziehen {#agenten}

Server und Agenten sollten dieselbe Version haben. Unter **Einstellungen › Server › Updates** aktualisierst du einzelne Agenten oder mit **Alle Agenten aktualisieren** alle auf die Version des Servers; die Signatur wird auch hier geprüft. Offline-Agenten folgen, sobald sie sich verbinden. Ältere Agenten (vor 0.2.0) und Agenten ohne Container startest du auf dem Host von Hand mit dem neuen Image neu. Volume und Einstellungen bleiben, ein neues Token ist nicht nötig.

## Wenn etwas schiefgeht {#probleme}

- `database schema is newer than this release supports`: Es läuft eine ältere Version als zuletzt. Starte die neue Version oder spiele die Sicherung zurück.
- `secret key: …`: `secret.key` fehlt oder `CON10ER_SECRET_KEY` ist falsch. Stelle den ursprünglichen Schlüssel wieder her.
