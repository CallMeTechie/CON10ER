---
title: Der eingebaute Chat
summary: Richte einen Modellanbieter ein und chatte direkt in CON10ER. Der Assistent handelt mit deinen Rechten, begrenzt auf die Rolle Assistent.
order: 20
related: [assistent/ueberblick, assistent/freigaben, assistent/einstellungen]
open_in: /assistant
open_in_label: KI-Assistent
keywords: [chat, anbieter, modell, api-schlüssel, anthropic, messages api, eigener endpunkt, quellen, unterhaltung]
updated: 0.2.0
questions: Welche Container laufen gerade nicht? | Wie sichere ich die CON10ER-Datenbank auf meine Storage Box?
---

Im **eingebauten Chat** fragst du den Assistenten in normaler Sprache, etwa „Warum ist der Container shop-api gestern abgestürzt?“.

## Anbieter einrichten {#einrichten}

1. Öffne **Einstellungen › KI-Assistent**, Bereich **Verbindung**. [In CON10ER öffnen: KI-Assistent](app:/settings?tab=assistant)
2. Klicke beim eingebauten Chat auf **Anbieter einstellen**.
3. Trag die Adresse einer Anthropic-kompatiblen Messages-API ein (Standard `https://api.anthropic.com`) oder einen eigenen Endpunkt.
4. Trag das **Modell** ein, so wie der Anbieter es nennt. Ohne Modell bleibt der Chat aus.
5. Trag den **API-Schlüssel** ein. Er wird verschlüsselt gespeichert und nie wieder angezeigt.

Modell-Anbieter in privaten Netzen, etwa ein eigener Proxy im LAN, erlaubst du mit `CON10ER_ASSISTANT_ALLOW_PRIVATE=true`.

## Mit dem Chat arbeiten {#nutzen}

- Stell Fragen zu deinen Hosts, Containern, Stacks, Scans, Jobs und Backups.
- Lass dir Bedienung erklären. Der Assistent sucht im Handbuch und nennt Quellen.
- Bitte um Änderungen. Der Assistent schlägt einen **Plan** vor, den du im Chat freigibst, siehe [Freigaben und Pläne](hb:assistent/freigaben).

Über dem Antworttext siehst du, welche Werkzeuge der Assistent gelesen hat. Ein Klick zeigt die Ausgabe.

## Deine Rechte {#rechte}

Im Chat handelt der Assistent mit **deinen** Rechten, aber nie mit mehr, als die Rolle Assistent erlaubt. Die Rolle Assistent enthält von Haus aus keine Verwaltung von Backups, Jobs und Git; sollen Backup-Ziele, Zeitpläne oder Git-Quellen auch über den Chat gehen, erweitert ein Administrator die Rolle unter **Zugriff › Rollen**. Den Chat nutzen darf, wer `assistant:use` hat (Operator und Administrator). Unterhaltungen ohne Aktivität werden nach `CON10ER_ASSISTANT_RETENTION_DAYS` gelöscht.
