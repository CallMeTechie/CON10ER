---
title: Dein erster Stack
summary: Starte eine erste Anwendung als Stack, schau dir Logs an und aktualisiere sie – Schritt für Schritt mit einem kleinen Beispiel.
order: 40
runtimes: [docker]
related: [stacks/was-ist-ein-stack, stacks/stack-anlegen, stacks/deploy-und-rollback, container/logs-und-terminal]
open_in: /stacks
open_in_label: Stacks
keywords: [erster stack, beispiel, whoami, nginx, deploy, anfänger]
updated: 0.2.0
questions: Welche Anwendung eignet sich als erster Stack? | Wie erreiche ich meinen Stack im Browser?
---

Am schnellsten verstehst du CON10ER mit einem kleinen Beispiel. Wir starten einen Webserver, der eine Testseite zeigt.

## Stack anlegen {#anlegen}

1. Öffne **Stacks** und klicke auf **Neuer Stack**. [In CON10ER öffnen: Stacks](app:/stacks)
2. Gib als Namen `hallo` ein und wähle den Host `local`.
3. Ersetze den Inhalt des Editors durch das Beispiel unten.
4. Klicke auf **Prüfen & deployen**. CON10ER prüft die Datei, zeigt dir den Plan und startet den Container.

```yaml compose.yaml
services:
  web:
    image: traefik/whoami:latest
    ports:
      - "8081:80"
    restart: unless-stopped
```

Öffne danach `http://<server>:8081`. Du siehst eine Seite mit Angaben zum Container.

## Logs ansehen {#logs}

Klicke im Stack auf den Dienst `web` und dann auf **Logs**. Dort siehst du jede Anfrage live. So findest du später auch Fehler in deinen Anwendungen.

## Ändern und zurückrollen {#aendern}

Ändere den Port auf `"8082:80"` und deploye erneut. CON10ER legt dafür eine neue **Revision** an. Gefällt dir das Ergebnis nicht, gehst du unter **Revisionen** mit einem Klick zurück, siehe [Deploy und Rollback](hb:stacks/deploy-und-rollback).

> [!TIPP]
> Statt YAML zu schreiben, kannst du im Tab **Grafisch** Dienste, Ports und Volumes anklicken. CON10ER schreibt die `compose.yaml` für dich.

## Aufräumen {#aufraeumen}

Brauchst du den Test-Stack nicht mehr, wähle im Stack **Stack löschen …** und hake **Vorher herunterfahren** an. Dann verschwinden auch die Container auf dem Host.
