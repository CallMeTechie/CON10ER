---
title: Container verwalten
summary: Container finden, starten, stoppen, neu starten und entfernen – und verstehen, was die Angaben in der Liste bedeuten.
order: 10
runtimes: [docker]
related: [container/logs-und-terminal, container/dateien, stacks/was-ist-ein-stack, zugriff/benutzer-und-rollen]
open_in: /containers
open_in_label: Container
keywords: [container, starten, stoppen, neustarten, entfernen, pausieren, status, healthcheck, ports]
updated: 0.2.0
questions: Warum startet mein Container immer neu? | Welche Container verbrauchen am meisten Speicher?
---

Unter **Container** siehst du alle Container deiner Hosts mit Status, Image, Ports und dem Stack, zu dem sie gehören. Oben links wählst du, ob du alle Hosts oder nur einen siehst.

## Die Liste lesen {#liste}

- **Status:** läuft, pausiert, gestoppt oder neu startend. Ein Healthcheck zeigt zusätzlich, ob die Anwendung im Container gesund ist.
- **Image:** die Vorlage des Containers. Ein Hinweis zeigt, wenn es ein Update gibt.
- **Ports:** welche Ports des Hosts auf den Container zeigen.
- **Stack:** gehört der Container zu einem Stack, verwaltest du ihn am besten dort.

Mit dem Suchfeld filterst du nach Name, Image oder Label.

## Aktionen {#aktionen}

Über das Menü eines Containers oder auf seiner Detailseite:

- **Starten**, **Stoppen**, **Neu starten**
- **Pausieren** und **Fortsetzen**: friert alle Prozesse ein, ohne den Container zu beenden.
- **Sofort beenden**: wie ein Stromausfall für den Container. Nur nutzen, wenn Stoppen hängt.
- **Entfernen**: löscht den Container. Optional werden auch anonyme Volumes gelöscht.

> [!ACHTUNG]
> Container eines Stacks entfernst du besser über den Stack. Sonst legt das nächste Deploy sie einfach neu an.

CON10ER schützt seine eigenen Container: Den Server-Container kannst du hier nicht stoppen oder entfernen.

## Die Detailseite {#details}

Ein Klick auf den Namen öffnet die Detailseite mit den Reitern **Übersicht**, **Logs & Terminal**, **Dateien**, **Umgebung**, **Netzwerk & Volumes**, **Statistiken** und **Inspect**. Werte von Umgebungsvariablen sind verdeckt, weil darin oft Passwörter stehen.

## Wer was darf {#rechte}

Jede Aktion hat ein eigenes Recht, zum Beispiel `container:start` oder `container:remove`. Die Rolle Betrachter sieht nur, der Operator darf alles. Mehr dazu unter [Benutzer und Rollen](hb:zugriff/benutzer-und-rollen).
