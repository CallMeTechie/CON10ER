---
title: Ausnahmen
summary: Nimm einen einzelnen Befund mit Begründung und Ablaufdatum aus der Bewertung, wenn er in deinem Fall nicht ausnutzbar ist.
order: 30
runtimes: [docker]
related: [schwachstellen/richtlinien, schwachstellen/scans, zugriff/audit-log]
open_in: /scans?tab=policies
open_in_label: Schwachstellen › Richtlinien
keywords: [ausnahme, exception, cve ignorieren, begründung, ablaufdatum, false positive]
updated: 0.12.0
---

Nicht jede Lücke betrifft dich. Steckt sie zum Beispiel in einem Teil, den dein Container nie nutzt, legst du eine **Ausnahme** an. Dann zählt der Befund bei Richtlinien nicht mehr. Auch die [Einordnung](hb:schwachstellen/scans#einordnung-ausnahmen) des Scans lässt ihn weg.

## Ausnahme anlegen {#anlegen}

1. Öffne **Schwachstellen › Richtlinien** und klicke unter **Ausnahmen** auf **Ausnahme anlegen**. Oder lege sie direkt im Deploy-Dialog beim Befund an.
2. Trag die **CVE** und das **Image** ein. Ohne Tag gilt die Ausnahme für alle Tags des Images.
3. Optional: das **Paket**.
4. Schreib eine **Begründung**, etwa „Die Lücke ist im Container nicht erreichbar“.
5. Wähle ein **Ablaufdatum**.

> [!TIPP]
> Wähle das Ablaufdatum kurz, etwa einen Monat. Abgelaufene Ausnahmen zeigt CON10ER als ABGELAUFEN, und der Befund zählt wieder.

## Wer Ausnahmen verwaltet {#rechte}

Ausnahmen und Richtlinien verwalten braucht das Recht `scan:policy`. Jede Änderung steht im Audit-Log.

## Ausnahmen und Fehlalarme der Module {#module}

Auch Befunde der [Scanner-Module](hb:schwachstellen/scanner-module) lassen sich ausnehmen – immer mit Begründung und Ablaufdatum:

- **Konfiguration:** eine Regel in einem Stack, auf Wunsch nur für einen Dienst.
- **Host-Check:** eine Prüfung auf einem Host.
- **Secret-Scan:** ein Fund als **Fehlalarm** (z. B. ein Testschlüssel).

Diese Ausnahmen gelten nur für den einen Stack bzw. Host. Anlegen darf sie, wer `scan:policy` hat oder auf dem Host scannen darf (`scan:run`), also z. B. der Admin eines Mandanten. Der KI-Assistent legt nie Ausnahmen oder Fehlalarme an.

