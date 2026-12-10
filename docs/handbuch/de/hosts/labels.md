---
title: Standort und Labels
summary: Ordne Hosts mit Standort und Labels. Labels filtern Listen und bestimmen, wo Scan-Richtlinien, Registry-Zugangsdaten und Wartungsfenster gelten.
order: 70
runtimes: [docker]
related: [schwachstellen/richtlinien, schwachstellen/registries, assistent/regeln]
open_in: /hosts
open_in_label: Hosts
keywords: [label, labels, standort, tag, filter, env=prod, gruppieren]
updated: 0.2.0
---

Hast du mehrere Hosts, hilft Ordnung. Jeder Host kann einen **Standort** und beliebig viele **Labels** haben.

## Labels vergeben {#labels}

1. Öffne **Hosts** und wähle beim Host **Bearbeiten**.
2. Trage einen Standort ein, zum Beispiel `Falkenstein` oder `Keller`.
3. Füge Labels hinzu: als `schlüssel=wert` wie `env=prod` oder als freien Tag wie `nas`. Enter oder Komma fügt ein Label hinzu.
4. Speichere.

Erlaubt sind Buchstaben, Ziffern und wenige Sonderzeichen. Pro Host gibt es eine Höchstzahl an Labels, die CON10ER dir beim Eingeben anzeigt.

## Wo Labels wirken {#wirkung}

- **Filter** auf der Hosts-Seite und auf Wunsch auch in der Seitenleiste.
- **Scan-Richtlinien:** eine Richtlinie für `env=prod` gilt für alle Hosts mit diesem Label, siehe [Scan-Richtlinien](hb:schwachstellen/richtlinien).
- **Registry-Zugangsdaten** lassen sich auf Hosts mit bestimmten Labels beschränken.
- **Wartungsfenster** des KI-Assistenten gelten für Hosts mit passenden Labels.

> [!TIPP]
> Einigt euch früh auf wenige Schlüssel, etwa `env=prod|staging|dev` und `team=…`. Dann bleiben Filter und Richtlinien übersichtlich.
