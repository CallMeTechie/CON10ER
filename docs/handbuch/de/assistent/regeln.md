---
title: Wartungsfenster, Limits und Sicherheitsnetze
summary: Lege fest, wann Pläne laufen dürfen, wie viele Aktionen pro Tag erlaubt sind und dass vor Änderungen gesichert und nach Deploys geprüft wird.
order: 40
related: [assistent/freigaben, hosts/labels, backups/ziele]
open_in: /settings?tab=assistant&sub=rules
open_in_label: Ausführungsregeln
keywords: [wartungsfenster, tageslimit, limit, backup vorher, healthcheck, zurückrollen, ausführungsregeln, sicherheitsnetz]
updated: 0.2.0
---

Unter **Einstellungen › KI-Assistent › Ausführungsregeln** legst du fest, wann und wie viel der Assistent ändern darf. Die Regeln gelten für Chat, MCP und API gleich.

## Wartungsfenster {#wartungsfenster}

Ein **Wartungsfenster** ist ein Zeitraum, etwa „So 02:00–04:00“, in dem freigegebene Pläne laufen dürfen. Fenster können für alle Hosts gelten oder nur für Hosts mit bestimmten Labels. Beim Freigeben wählst du das nächste Fenster als Zeitpunkt.

- Läuft ein Plan bis zum Ende des Fensters nicht, verfällt die Freigabe und du bekommst eine Nachricht.
- Optional darfst du „Sofort“ auch außerhalb der Fenster wählen, dann aber nur mit zweiter Freigabe.

[In CON10ER öffnen: Ausführungsregeln](app:/settings?tab=assistant&sub=rules)

## Tageslimit {#tageslimit}

Das **Tageslimit** begrenzt, wie viele ändernde Aktionen pro Tag laufen. Lesen zählt nicht. Um 00:00 beginnt ein neuer Tag. Ist das Limit erreicht, hält CON10ER Pläne an oder bricht sie ab und benachrichtigt die Administratoren.

## Sicherheitsnetze {#sicherheitsnetze}

- **Backup vor Änderungen:** Vor jedem ändernden Schritt sichert CON10ER die betroffenen Volumes und die Compose-Datei auf ein Ziel deiner Wahl. Der Schritt erscheint im Plan und lässt sich nicht abwählen.
- **Zurückrollen bei fehlgeschlagenem Healthcheck:** Nach einem Deploy prüft CON10ER die Container. Schlägt der Healthcheck fehl, rollt es auf die vorherige Revision zurück.

> [!TIPP]
> Richte zuerst ein Backup-Ziel ein, dann das Sicherheitsnetz. Ohne Ziel kann CON10ER vor Änderungen nicht sichern.
