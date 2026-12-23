---
title: Der eingebaute Chat
summary: Richte einen Modellanbieter ein und chatte direkt in CON10ER. Der Assistent handelt mit deinen Rechten, begrenzt auf die Rolle Assistent.
order: 20
related: [assistent/ueberblick, assistent/freigaben, assistent/einstellungen]
open_in: /assistant
open_in_label: KI-Assistent
keywords: [chat, anbieter, modell, api-schlüssel, anthropic, messages api, eigener endpunkt, quellen, unterhaltung]
updated: 0.4.1
questions: Welche Container laufen gerade nicht? | Wie sichere ich die CON10ER-Datenbank auf meine Storage Box?
---

Im **eingebauten Chat** fragst du den Assistenten in normaler Sprache, etwa „Warum ist der Container shop-api gestern abgestürzt?“.

## Anbieter einrichten {#einrichten}

1. Öffne **Einstellungen › Server › KI-Anbindung**. [In CON10ER öffnen: KI-Anbindung](app:/settings/server/ai)
2. Klicke beim eingebauten Chat auf **Anbieter einstellen**.
3. Trag die Adresse einer Anthropic-kompatiblen Messages-API ein (Standard `https://api.anthropic.com`) oder einen eigenen Endpunkt.
4. Klicke beim **Modell** auf **Modelle laden** und wähle eins aus der Liste; die neuesten stehen oben. CON10ER fragt die Liste mit deinem Schlüssel beim Anbieter ab (`/v1/models`). Bietet der Anbieter keine Liste an, trägst du das Modell von Hand ein, so wie der Anbieter es nennt. Ohne Modell bleibt der Chat aus.
5. Trag den **API-Schlüssel** ein. Er wird verschlüsselt gespeichert und nie wieder angezeigt.

Modell-Anbieter in privaten Netzen, etwa ein eigener Proxy im LAN, erlaubst du mit `CON10ER_ASSISTANT_ALLOW_PRIVATE=true`.

## Mit dem Chat arbeiten {#nutzen}

- Stell Fragen zu deinen Hosts, Containern, Stacks, Scans, Jobs und Backups.
- Lass dir Bedienung erklären. Der Assistent sucht im Handbuch und nennt Quellen.
- Bitte um Änderungen. Der Assistent schlägt einen **Plan** vor, den du im Chat freigibst, siehe [Freigaben und Pläne](hb:assistent/freigaben).

Den Chat gibt es auch als Seitenleiste neben jeder Seite – mit derselben Unterhaltung, dem Kontext der Seite und Plänen, die du live mitverfolgst: [Der Assistent auf jeder Seite](hb:assistent/seitenleiste).

Frühere Unterhaltungen stehen mit Datum unter **Verlauf** neben dem Chat, auf dem Handy im Menü oben rechts. Ein Klick öffnet sie wieder; der Link in der Adresszeile führt später an dieselbe Stelle.

Über dem Antworttext siehst du, welche Werkzeuge der Assistent gelesen hat. Ein Klick zeigt die Ausgabe.

## Deine Rechte {#rechte}

Im Chat handelt der Assistent mit **deinen** Rechten, aber nie mit mehr, als die Rolle Assistent erlaubt. Die Rolle Assistent darf von Haus aus fast alles verwalten – Hosts, Container, Stacks, Backups, Zeitpläne, Git, Registries, Scan-Richtlinien, Benachrichtigungen, HTTPS und Updates –, aber nie Benutzer, Rollen, Tokens oder Anmeldeanbieter, kein Terminal und keine Dateien. Jede Änderung ist ein Plan, den du freigibst. Einschränken kannst du die Rolle unter **Einstellungen › Mandant › Benutzer & Rollen › Rollen**. Den Chat nutzen darf, wer `assistant:use` hat (Operator und Administrator). Unterhaltungen ohne Aktivität werden nach `CON10ER_ASSISTANT_RETENTION_DAYS` gelöscht.
