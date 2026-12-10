---
title: Claude Code, Codex & Co. per MCP verbinden
summary: Verbinde externe KI-Clients über den MCP-Server unter /mcp. Du brauchst ein Dienstkonto mit der Rolle Assistent und ein Token.
order: 10
related: [mcp/werkzeuge, mcp/rest-api, zugriff/dienstkonten-und-tokens, assistent/freigaben]
open_in: /settings?tab=assistant
open_in_label: Einstellungen › KI-Assistent
keywords: [mcp, model context protocol, claude code, claude desktop, codex, cursor, client, /mcp, token, dienstkonto, verbinden]
updated: 0.2.0
questions: Wie verbinde ich Claude Code mit CON10ER? | Welche Rechte bekommt ein MCP-Client?
---

Über **MCP** (Model Context Protocol) können KI-Clients wie Claude Code, Claude Desktop oder Codex CON10ER bedienen. Sie nutzen dieselben Werkzeuge wie der eingebaute Chat und dieselben Freigaben.

## Was du brauchst {#voraussetzungen}

- Die Adresse des MCP-Servers: `<CON10ER_PUBLIC_URL>/mcp`, etwa `https://con10er.example.com/mcp`. Sie steht auch unter **Einstellungen › KI-Assistent › Verbindung**.
- Ein **Dienstkonto** mit der Rolle **Assistent** und ein **API-Token** davon. Persönliche Tokens lehnt der MCP-Server ab.

## Dienstkonto und Token anlegen {#token}

1. Öffne **Einstellungen › KI-Assistent** und klicke unter **Konto und Reichweite** auf **Dienstkonto anlegen**. Oder lege es unter **Zugriff › Dienstkonten** an.
2. Wähle die Rolle **Assistent**.
3. Erzeuge ein Token, am besten mit Ablaufdatum, und kopiere es.
4. Optional: Beschränke das Konto mit Rollenbindungen auf bestimmte Hosts.

> [!ACHTUNG]
> Das Token bestimmt, was der Client sehen und beantragen darf. Gib einem Client nie ein Token mit mehr Rechten als nötig, und lege es nicht in ein Repository.

## Claude Code {#claude-code}

```bash Terminal
claude mcp add --transport http con10er https://con10er.example.com/mcp \
  --header "Authorization: Bearer c10t_…"
```

Danach fragst du in Claude Code zum Beispiel „Welche Container auf web-01 laufen nicht?“. Änderungen landen als Freigabe in CON10ER.

## Codex und andere Clients {#andere}

Viele Clients lesen eine JSON-Konfiguration für Remote-MCP-Server, etwa Claude Desktop oder Cursor:

```json mcp.json
{
  "mcpServers": {
    "con10er": {
      "type": "http",
      "url": "https://con10er.example.com/mcp",
      "headers": { "Authorization": "Bearer c10t_…" }
    }
  }
}
```

Für die Codex-CLI trägst du den Server in `~/.codex/config.toml` ein. Das Token liest Codex aus einer Umgebungsvariable:

```text ~/.codex/config.toml
[mcp_servers.con10er]
url = "https://con10er.example.com/mcp"
bearer_token_env_var = "CON10ER_TOKEN"
```

Setze vor dem Start von Codex die Variable, zum Beispiel mit `export CON10ER_TOKEN=c10t_…`. Der Befehl `codex mcp add` kennt für HTTP-Server keine Option für ein Bearer-Token; trag den Server deshalb wie oben in die Datei ein (Stand der Codex-Dokumentation: Dezember 2026).

Die genauen Schlüssel können sich zwischen Client-Versionen ändern; schau im Zweifel in die Dokumentation deines Clients. Wichtig ist immer: Transport **HTTP** (Streamable HTTP), Adresse `/mcp` und der Header `Authorization: Bearer c10t_…`.

## Wenn es nicht klappt {#probleme}

| Antwort | Ursache |
|---|---|
| 401 | Token fehlt, ist abgelaufen oder widerrufen. |
| 403 „only API tokens of service accounts“ | Das Token gehört zu einer Person, nicht zu einem Dienstkonto. |
| 403 „cross-origin“ | Ein Browser ruft `/mcp` von einer fremden Seite auf; das ist gesperrt. |
| 429 | Mehr als `CON10ER_MCP_RATE_LIMIT` Anfragen pro Minute (Standard 120). |
| 503 „kill switch“ | Der Assistent ist per Not-Aus gesperrt. |
