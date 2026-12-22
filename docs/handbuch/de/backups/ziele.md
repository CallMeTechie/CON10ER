---
title: Backup-Ziele
summary: Ziele sind restic-Repositories: ein Verzeichnis auf dem Host, S3, Backblaze B2, ein restic-REST-Server oder ein SFTP-Server wie die Hetzner Storage Box.
order: 20
runtimes: [docker]
related: [backups/richtlinien, backups/probleme, backups/con10er-datenbank, glossar/begriffe#sftp]
open_in: /backups?tab=repositories
open_in_label: Backups › Ziele
keywords: [ziel, backup-ziel, repository, sftp, storage box, storage-box, hetzner, s3, b2, backblaze, rest-server, ssh-schlüssel, known_hosts, fingerprint]
updated: 0.2.0
questions: Wie richte ich eine Hetzner Storage Box als Ziel ein? | Was mache ich, wenn ich das restic-Passwort verliere?
---

Ein **Ziel** ist ein restic-Repository, in das deine Richtlinien sichern. Du legst es einmal an und nutzt es für beliebig viele Richtlinien.

## Arten von Zielen {#arten}

| Art | Wofür | Was du brauchst |
|---|---|---|
| Verzeichnis auf dem Host | schnelle lokale Kopie, z. B. auf einer zweiten Platte | Pfad auf dem Host |
| SFTP | Storage Box, NAS oder anderer Server per SSH | Host, Port, Benutzer, Pfad, SSH-Schlüssel |
| S3-kompatibel | AWS, MinIO, Wasabi und andere | Endpunkt, Bucket, Zugangsschlüssel |
| Backblaze B2 | günstiger Cloud-Speicher | Account-ID und Application-Key |
| restic REST-Server | eigener restic-Server | URL, optional Passwort |

Ein Verzeichnis-Ziel ist an einen Host gebunden. Die anderen Ziele kann jeder Host erreichen, der dorthin Netzverbindung hat.

## SFTP-Ziel einrichten {#sftp}

1. Öffne **Backups**, Reiter **Ziele**, und klicke auf **Ziel hinzufügen**.
2. Wähle die Art **SFTP** und trag Host, Port, Benutzer und den **Pfad auf dem Ziel** ein. Hetzner Storage Boxen nutzen Port `23`.
3. Wähle beim SSH-Schlüssel **Schlüssel erzeugen** und trag den öffentlichen Teil auf dem Ziel ein.
4. Klicke beim Host-Schlüssel auf **Abrufen**, vergleiche den Fingerprint und bestätige ihn.
5. Erzeuge ein **restic-Passwort**, klicke auf **Verbindung testen** und dann auf **Anlegen und initialisieren**.

[In CON10ER öffnen: Backups › Ziele](app:/backups?tab=repositories)

## SSH-Schlüssel {#schluessel}

Für ein SFTP-Ziel erzeugt CON10ER einen eigenen SSH-Schlüssel (ed25519). Der private Teil bleibt verschlüsselt in CON10ER. Den öffentlichen Teil trägst du auf dem Ziel in `authorized_keys` ein, bei der Storage Box zum Beispiel über die Hetzner-Konsole oder mit `ssh-copy-id`.

Alternativ fügst du einen vorhandenen privaten Schlüssel im OpenSSH-Format ein, optional mit Passphrase. Die Passphrase dient nur zum Entschlüsseln beim Speichern und wird nicht gespeichert.

## Host-Schlüssel prüfen {#host-schluessel}

Damit sich kein fremder Server als dein Ziel ausgeben kann, merkt sich CON10ER den Host-Schlüssel des Ziels (`known_hosts`).

1. Klicke auf **Abrufen**. CON10ER fragt den Schlüssel über einen deiner Hosts ab.
2. Vergleiche den **Fingerprint** mit der Angabe deines Anbieters, bevor du ihn übernimmst.
3. Hake an, dass er übereinstimmt. Erst dann verbindet sich CON10ER.

> [!ACHTUNG]
> Ändert sich der Host-Schlüssel später, bricht jede Verbindung ab. Das ist Absicht. Was du dann tust, steht unter [Host-Schlüssel hat sich geändert](hb:backups/probleme#host-schluessel-geaendert).

## Das restic-Passwort {#passwort}

Das Passwort verschlüsselt alle Daten im Ziel. Mit **Erzeugen** bekommst du ein sicheres Passwort. CON10ER speichert es verschlüsselt und zeigt es nie wieder an.

> [!ACHTUNG]
> Ohne dieses Passwort lassen sich die Backups nicht lesen. Bewahre es zusätzlich außerhalb von CON10ER auf, etwa in deinem Passwort-Manager. Fällt der Server aus, brauchst du es für die Wiederherstellung.

## Belegung {#belegung}

Unter **Ziele und Belegung** siehst du, wie voll jedes Ziel ist. Für Ziele ohne eigene Größenangabe, etwa einen S3-Bucket, kannst du ein Kontingent in GB eintragen. Ziele über 80 % hebt die Backups-Seite hervor.

## Ziele und Mandanten {#mandanten}

Ein Host sichert nur auf Ziele seines eigenen Mandanten. Denn der Host bekommt die Zugangsdaten des Ziels. Lege für Hosts eines anderen Mandanten dort ein eigenes Ziel an.

## Netzwerk {#netz}

S3- und REST-Ziele in privaten Netzen (etwa MinIO im Heimnetz) sind gesperrt, außer mit `CON10ER_BACKUP_ALLOW_PRIVATE=true` oder einem Eintrag in `CON10ER_BACKUP_ALLOW_HOSTS`.
