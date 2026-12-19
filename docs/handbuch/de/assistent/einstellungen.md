---
title: Stufen, Werkzeuge und Not-Aus
summary: Alle Einstellungen des Assistenten im Überblick – Verbindung, Freigabe-Stufen, Ausführungsregeln, Werkzeuge und der Not-Aus.
order: 50
related: [assistent/freigaben, assistent/regeln, mcp/werkzeuge]
open_in: /settings/server/ai
open_in_label: KI-Anbindung
keywords: [rechte, nur lesen, hosts beschränken, einstellungen, not-aus, kill switch, sperren, werkzeuge, stufen, verbindung, assistent abschalten]
updated: 0.8.0
---

Seit 0.6.0 liegen die Einstellungen des Assistenten an drei Stellen unter **Einstellungen**: die Anbindung an den Server (Anbieter, Schlüssel, Zugang) unter **Server › KI-Anbindung**, was der Assistent im Mandanten darf unter **Mandant › KI-Assistent** und die Zeitfenster unter **Mandant › Wartungsfenster**.

## Die Bereiche {#bereiche}

- **KI-Anbindung** (Server): der Chat in CON10ER (Anbieter, Schlüssel, Modell), **Für Mandanten freigeben** (siehe [Anbieter-Zugang für Mandanten freigeben](hb:assistent/anbieter-freigeben)), **Mit Claude, Codex & Co. verbinden** mit den verbundenen Clients und ganz unten **Erweitert** für Dienstkonten und Tokens von Hand.
- **KI-Assistent › Verbindung** (Mandant): ob der Chat eingerichtet ist und ein optionaler eigener Modellanbieter, siehe [Verbindung des Assistenten](hb:assistent/verbindung).
- **KI-Assistent › Freigabe-Stufen** (Mandant): **Was darf der Assistent?** und welche Stufe wie viele Freigaben braucht.
- **Wartungsfenster** (Mandant): Zeitfenster, Tageslimit und Sicherheitsnetze, siehe [Regeln](hb:assistent/regeln).
- **KI-Assistent › Werkzeuge** (Mandant): alle Werkzeuge mit Stufe und benötigtem Recht.
- **KI-Assistent › Not-Aus** (Mandant): den Assistenten sofort sperren.

Freigabe-Stufen, Werkzeuge, Not-Aus, „Was darf der Assistent?“ und die Wartungsfenster gelten je Mandant: Die Admins eines Mandanten stellen sie für ihren Mandanten ein (Recht `assistant:manage`), ohne andere Mandanten zu berühren. Die KI-Anbindung des Servers (Anbieter, Modell, Schlüssel) gehört dem Betreiber; ein Mandant kann zusätzlich einen eigenen Schlüssel hinterlegen, der für ihn Vorrang hat.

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

Der Not-Aus gilt für den Mandanten, in dem du ihn umlegst; ein- und ausschalten darf, wer dort `assistant:manage` hat (die Admins des Mandanten). Der Not-Aus steht im Audit-Log.

> [!TIPP]
> Verhält sich ein Assistent merkwürdig, sperre ihn zuerst und schau dann ins Audit-Log. Das kostet dich nichts.
