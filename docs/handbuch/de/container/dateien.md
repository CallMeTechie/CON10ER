---
title: Dateien und Volumes
summary: Mit dem Datei-Browser Dateien in Containern und Volumes ansehen, bearbeiten, hoch- und herunterladen.
order: 30
runtimes: [docker]
related: [stacks/volumes-und-bind-mounts, backups/grundlagen, container/container]
open_in: /volumes
open_in_label: Volumes
keywords: [dateien, datei-browser, volume, hochladen, herunterladen, editor, config bearbeiten]
updated: 0.2.0
---

Der Datei-Browser steckt im Container im Reiter **Dateien** und bei Volumes hinter **Durchsuchen**. Er funktioniert auch bei gestoppten Containern und über Agenten.

## Was du tun kannst {#funktionen}

- Ordner ansehen und Dateien lesen.
- Textdateien bis 1 MiB im Editor bearbeiten und mit Strg+S speichern.
- Dateien hoch- und herunterladen, Ordner als `.tar.gz`.
- In Volumes zusätzlich löschen und umbenennen.

In Containern gehen Löschen und Umbenennen nicht, weil Docker dafür nichts anbietet. Bearbeite solche Dateien besser im Volume.

## So arbeitet CON10ER im Volume {#volumes}

Für Volumes startet CON10ER kurz einen kleinen Hilfscontainer (`busybox`) ohne Netz, der das Volume einbindet. Beim Lesen ist es nur lesend eingebunden. Danach wird der Hilfscontainer wieder entfernt.

> [!ACHTUNG]
> Ändere Dateien laufender Datenbanken nicht von Hand. Halte die Anwendung vorher an oder nutze ihre eigenen Werkzeuge.

## Rechte {#rechte}

`file:read` erlaubt Lesen und Herunterladen, `file:write` alles andere. Betrachter, Auditor und Assistent haben keinen Dateizugriff, weil in Dateien Geheimnisse stehen können. Mit `CON10ER_FILES_READ_ONLY=true` verbietest du Änderungen für alle.
