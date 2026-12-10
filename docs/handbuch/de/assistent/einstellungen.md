---
title: Stufen, Werkzeuge und Not-Aus
summary: Alle Einstellungen des Assistenten im Überblick – Verbindung, Freigabe-Stufen, Ausführungsregeln, Werkzeuge und der Not-Aus.
order: 50
related: [assistent/freigaben, assistent/regeln, mcp/werkzeuge]
open_in: /settings?tab=assistant
open_in_label: Einstellungen › KI-Assistent
keywords: [einstellungen, not-aus, kill switch, sperren, werkzeuge, stufen, verbindung, assistent abschalten]
updated: 0.2.0
---

Die Einstellungen findest du unter **Einstellungen › KI-Assistent**. Sie sind in fünf Bereiche gegliedert.

## Die Bereiche {#bereiche}

- **Verbindung:** MCP-Server, eingebauter Chat und REST-API, dazu das Dienstkonto des Assistenten.
- **Freigabe-Stufen:** welche Stufe automatisch läuft und welche wie viele Freigaben braucht.
- **Ausführungsregeln:** Wartungsfenster, Tageslimit und Sicherheitsnetze, siehe [Regeln](hb:assistent/regeln).
- **Werkzeuge:** alle Werkzeuge mit Stufe und benötigtem Recht.
- **Not-Aus:** den Assistenten sofort sperren.

## Werkzeuge {#werkzeuge}

Die Liste zeigt jedes Werkzeug mit Beschreibung, Stufe und dem Recht, das es braucht. Ein Werkzeug steht dem Assistenten nur zur Verfügung, wenn sein Konto dieses Recht hat. Es gibt Werkzeuge für fast jede Funktion von CON10ER; was bewusst fehlt, steht unter [Was externe Assistenten können](hb:mcp/werkzeuge#fehlt).

## Not-Aus {#not-aus}

**Assistent sperren** wirkt sofort:

- MCP, Chat und die Tokens von Assistent-Dienstkonten werden abgewiesen.
- Offene Anfragen werden abgebrochen, laufende Pläne angehalten.

Wieder einschalten darf nur, wer `settings:manage` hat. Der Not-Aus steht im Audit-Log.

> [!TIPP]
> Verhält sich ein Assistent merkwürdig, sperre ihn zuerst und schau dann ins Audit-Log. Das kostet dich nichts.
