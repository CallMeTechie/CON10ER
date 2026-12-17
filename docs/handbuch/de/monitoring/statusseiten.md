---
title: Statusseiten
summary: Eine öffentliche, nur lesende Seite zeigt deinen Kunden ausgewählte Dienste mit Verfügbarkeit der letzten 90 Tage und Meldungen – ohne Anmeldung und ohne interne Details.
order: 40
related: [monitoring/uptime, domains/projekt]
open_in: /monitoring/status-pages
open_in_label: Monitoring › Statusseiten
keywords: [statusseite, status, öffentlich, kunden, verfügbarkeit, störung, meldung, abonnieren, atom, feed]
updated: 0.4.0
---

Eine **Statusseite** zeigt deinen Kunden, ob deine Dienste laufen. Sie ist öffentlich, braucht keine Anmeldung und lässt sich nur lesen.

## Anlegen {#anlegen}

Unter **Monitoring › Statusseiten** legst du eine Seite an: Titel, Untertitel und die Uptime-Checks, die sie zeigen soll. Jeder Dienst bekommt einen **öffentlichen Namen** und optional einen Text, z. B. „Akten-Portal – akten.kanzlei-weber.de“. Optional gehört die Seite zu einem Projekt (Stack).

## Was öffentlich ist {#oeffentlich}

Die Seite zeigt nur:

- die öffentlichen Namen und Texte, die du eingetragen hast,
- den aktuellen Zustand (betriebsbereit, verlangsamt, Ausfall) und die Verfügbarkeit der letzten 90 Tage als Balken,
- Meldungen zu Vorfällen der letzten 90 Tage mit Zeit und Dauer.

Ziele, Adressen, Fehlermeldungen, Hosts und der Name deines Mandanten erscheinen nie. Abgelaufene oder bald ablaufende Zertifikate bleiben intern.

## Adresse {#adresse}

CON10ER erzeugt die Adresse selbst: `https://<dein-con10er>/status/<name>-<zufall>`. Der zufällige Teil hat 16 Zeichen, niemand kann ihn erraten. Ausgeschaltete oder gelöschte Seiten sind sofort nicht mehr erreichbar. **Öffnen** in der Liste zeigt die Seite mit einem Vorschau-Hinweis.

Eine **eigene Domain** (z. B. `status.kanzlei-weber.de`) kannst du schon eintragen; ausgeliefert wird sie mit dem eigenen Eingang (CON10ER Edge) bzw. über GateControl.

## Updates abonnieren {#abonnieren}

**Updates abonnieren** liefert die Meldungen als Atom-Feed (`/status/<name>/feed.atom`), den jeder Feed-Reader und viele Chat-Programme lesen.
