---
title: Stufen, Werkzeuge und Not-Aus
summary: Alle Einstellungen des Assistenten im Überblick – Verbindung, Freigabe-Stufen, Ausführungsregeln, Werkzeuge und der Not-Aus.
order: 50
related: [assistent/freigaben, assistent/regeln, mcp/werkzeuge]
open_in: /settings?tab=assistant
open_in_label: Einstellungen › KI-Assistent
keywords: [rechte, nur lesen, hosts beschränken, einstellungen, not-aus, kill switch, sperren, werkzeuge, stufen, verbindung, assistent abschalten]
updated: 0.4.1
---

Die Einstellungen findest du unter **Einstellungen › KI-Assistent**. Sie sind in fünf Bereiche gegliedert.

## Die Bereiche {#bereiche}

- **Verbindung:** der Chat in CON10ER (Anbieter, Schlüssel, Modell), **Was darf der Assistent?**, **Mit Claude, Codex & Co. verbinden** mit den verbundenen Clients und ganz unten **Erweitert** für Dienstkonten und Tokens von Hand.
- **Freigabe-Stufen:** welche Stufe automatisch läuft und welche wie viele Freigaben braucht.
- **Ausführungsregeln:** Wartungsfenster, Tageslimit und Sicherheitsnetze, siehe [Regeln](hb:assistent/regeln).
- **Werkzeuge:** alle Werkzeuge mit Stufe und benötigtem Recht.
- **Not-Aus:** den Assistenten sofort sperren.

## Was darf der Assistent? {#rechte}

Eine Einstellung für den Chat und alle Clients, deren Zugang CON10ER angelegt hat (und alle anderen Dienstkonten mit der Rolle Assistent):

- **Nur lesen:** Der Assistent sieht Hosts, Container, Stacks, Logs und Backups, schlägt aber nichts vor.
- **Lesen und Änderungen vorschlagen** (Standard): Jede Änderung wird eine Freigabe-Anfrage; ausgeführt wird erst, wenn ein Mensch zustimmt.
- **Auf bestimmte Hosts beschränken:** Andere Hosts sieht der Assistent dann gar nicht.

Im Chat bleibt außerdem die Obergrenze, was die Person selbst darf. Ein Dienstkonto für den Chat brauchst du nicht: Der Chat handelt mit deinen Rechten, begrenzt durch diese Einstellung.

## Werkzeuge {#werkzeuge}

Die Liste zeigt jedes Werkzeug mit Beschreibung, Stufe und dem Recht, das es braucht. Ein Werkzeug steht dem Assistenten nur zur Verfügung, wenn sein Konto dieses Recht hat. Es gibt Werkzeuge für fast jede Funktion von CON10ER; was bewusst fehlt, steht unter [Was externe Assistenten können](hb:mcp/werkzeuge#fehlt).

## Not-Aus {#not-aus}

**Assistent sperren** wirkt sofort:

- MCP, Chat und die Tokens von Assistent-Dienstkonten werden abgewiesen.
- Offene Anfragen werden abgebrochen, laufende Pläne angehalten.

Wieder einschalten darf nur, wer `settings:manage` hat. Der Not-Aus steht im Audit-Log.

> [!TIPP]
> Verhält sich ein Assistent merkwürdig, sperre ihn zuerst und schau dann ins Audit-Log. Das kostet dich nichts.
