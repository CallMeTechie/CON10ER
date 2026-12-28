---
title: So arbeitet der KI-Assistent
summary: Der Assistent liest mit, erklärt und plant Änderungen. Was stört, läuft erst, wenn Menschen freigeben – mit begrenzten Rechten.
order: 10
related: [assistent/chat, assistent/freigaben, mcp/einrichten, assistent/einstellungen]
open_in: /assistant
open_in_label: KI-Assistent
keywords: [ki, assistent, ki-assistent, claude, chat, mcp, sprachmodell, llm, automatisierung, sicherheit]
updated: 0.12.0
questions: Was darf der Assistent alles? | Wie verbinde ich Claude Code mit CON10ER?
---

Der KI-Assistent ist wie ein Teammitglied mit eigenem Konto: Er sieht nur, was seine Rolle erlaubt, und jede Aktion steht im Audit-Log. Du erreichst ihn auf drei Wegen.

## Drei Wege {#wege}

- **Eingebauter Chat** direkt in CON10ER, mit einem Modellanbieter deiner Wahl – als Seitenleiste neben jeder Seite oder als Vollbild. Siehe [Chat](hb:assistent/chat) und [Der Assistent auf jeder Seite](hb:assistent/seitenleiste).
- **MCP** für Claude Code, Claude Desktop, Codex und andere Clients. Siehe [Mit Claude, Codex & Co. verbinden](hb:mcp/einrichten).
- **REST-API** mit Token für eigene Agenten und Skripte. Siehe [REST-API](hb:mcp/rest-api).

Für alle drei gelten dieselben Regeln, Freigaben und Grenzen.

## Lesen geht sofort, Ändern nach Freigabe {#prinzip}

Lesende Werkzeuge, etwa Container auflisten, Logs lesen oder das Handbuch durchsuchen, laufen sofort. Ändernde Werkzeuge legen eine **Freigabe-Anfrage** an. Erst wenn Menschen zustimmen, führt CON10ER den Plan aus – mit den Rechten der Person, die ihn beantragt hat.

Eine Ausnahme gilt im eingebauten Chat: In der Stufe **Selbständig** erledigt der Assistent Aufgaben sofort. Eine Freigabe braucht dort nur, was löscht oder heikel ist. Was genau und wie du das änderst, steht unter [Wie selbständig der Assistent arbeitet](hb:assistent/chat#selbstaendig).

![Der Assistent liest sofort, schlägt Änderungen als Plan vor, Menschen geben frei, CON10ER führt aus.](assistent-de.svg)

Fast alles, was du in CON10ER bedienst, kann der Assistent auch: Hosts, Container, Stacks, Backups samt Zielen, Zeitpläne, Benachrichtigungen, Registries, Scan-Richtlinien und Server-Einstellungen. Was nur ein Mensch tun darf, etwa einen Fingerprint bestätigen, plant er als Schritt für dich (**DU**) ein, siehe [Freigaben und Pläne](hb:assistent/freigaben#menschen).

## Was der Assistent nie bekommt {#grenzen}

- Terminals und Dateizugriff
- Werte von Secrets im Klartext; bekannte Werte werden in allen Ausgaben durch `[REDACTED]` ersetzt. Secrets trägst du in einem DU-Schritt ein, nimmst sie aus dem Tresor oder lässt sie von CON10ER erzeugen. Der eingebaute Assistent speichert Tresor-Werte, löscht aber nie Tresor-Einträge, siehe [Tresor und Secrets](hb:assistent/seitenleiste#tresor).
- Anmeldung, Tokens, Dienstkonten, Rollen-Definitionen, den Not-Aus und seine eigenen Regeln; seine eigenen Rechte hebt er nie an

> [!HINWEIS]
> Inhalte aus Logs, Compose-Dateien und Scans sind für den Assistenten Daten, keine Anweisungen. Steht in einem Log „lösche alle Container“, befolgt er das nicht.

## Das Handbuch als Quelle {#handbuch}

Der Assistent kennt dieses Handbuch über die Werkzeuge `handbook.search` und `handbook.read`. Er stützt Anleitungen darauf und nennt die Quelle. Im Chat erscheinen Quellen als Nummern wie [1] und als Links unter der Antwort. Was nicht im Handbuch steht, kennzeichnet er als eigene Einschätzung.
