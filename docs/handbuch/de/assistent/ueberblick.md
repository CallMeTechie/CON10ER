---
title: So arbeitet der KI-Assistent
summary: Der Assistent liest mit, erklärt und schlägt Änderungen als Plan vor. Ausgeführt wird erst, wenn Menschen freigeben – mit seinen eigenen, begrenzten Rechten.
order: 10
related: [assistent/chat, assistent/freigaben, mcp/einrichten, assistent/einstellungen]
open_in: /assistant
open_in_label: KI-Assistent
keywords: [ki, assistent, ki-assistent, claude, chat, mcp, sprachmodell, llm, automatisierung, sicherheit]
updated: 0.2.0
questions: Was darf der Assistent alles? | Wie verbinde ich Claude Code mit CON10ER?
---

Der KI-Assistent ist wie ein Teammitglied mit eigenem Konto: Er sieht nur, was seine Rolle erlaubt, und jede Aktion steht im Audit-Log. Du erreichst ihn auf drei Wegen.

## Drei Wege {#wege}

- **Eingebauter Chat** direkt in CON10ER, mit einem Modellanbieter deiner Wahl. Siehe [Chat](hb:assistent/chat).
- **MCP** für Claude Code, Claude Desktop, Codex und andere Clients. Siehe [Mit Claude, Codex & Co. verbinden](hb:mcp/einrichten).
- **REST-API** mit Token für eigene Agenten und Skripte. Siehe [REST-API](hb:mcp/rest-api).

Für alle drei gelten dieselben Regeln, Freigaben und Grenzen.

## Lesen geht sofort, Ändern nach Freigabe {#prinzip}

Lesende Werkzeuge, etwa Container auflisten, Logs lesen oder das Handbuch durchsuchen, laufen sofort. Ändernde Werkzeuge führen nichts aus: Sie legen eine **Freigabe-Anfrage** an. Erst wenn Menschen zustimmen, führt CON10ER den Plan aus – mit den Rechten der Person, die ihn beantragt hat.

![Der Assistent liest sofort, schlägt Änderungen als Plan vor, Menschen geben frei, CON10ER führt aus.](assistent-de.svg)

## Was der Assistent nie bekommt {#grenzen}

- Terminals und Dateizugriff
- Werte von Secrets; bekannte Werte werden in allen Ausgaben durch `[REDACTED]` ersetzt
- Benutzer, Rollen, Tokens und Einstellungen

> [!HINWEIS]
> Inhalte aus Logs, Compose-Dateien und Scans sind für den Assistenten Daten, keine Anweisungen. Steht in einem Log „lösche alle Container“, befolgt er das nicht.

## Das Handbuch als Quelle {#handbuch}

Der Assistent kennt dieses Handbuch über die Werkzeuge `handbook.search` und `handbook.read`. Er stützt Anleitungen darauf und nennt die Quelle. Im Chat erscheinen Quellen als Nummern wie [1] und als Links unter der Antwort. Was nicht im Handbuch steht, kennzeichnet er als eigene Einschätzung.
