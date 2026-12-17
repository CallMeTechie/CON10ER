---
title: Claude Code, Codex & Co. per MCP verbinden
summary: Verbinde externe KI-Clients über den MCP-Server unter /mcp – Claude per OAuth-Anmeldung, andere Clients mit dem Token eines Dienstkontos mit der Rolle Assistent.
order: 10
related: [mcp/werkzeuge, mcp/rest-api, zugriff/dienstkonten-und-tokens, assistent/freigaben]
open_in: /settings?tab=assistant
open_in_label: Einstellungen › KI-Assistent
keywords: [mcp, model context protocol, claude, claude.ai, konnektor, oauth, cimd, claude code, claude desktop, codex, cursor, client, /mcp, token, dienstkonto, verbinden, verbundene clients]
updated: 0.4.1
questions: Wie verbinde ich Claude Code mit CON10ER? | Wie verbinde ich Claude (claude.ai) per OAuth? | Welche Rechte bekommt ein MCP-Client?
---

Über **MCP** (Model Context Protocol) können KI-Clients wie Claude Code, Claude Desktop oder Codex CON10ER bedienen. Sie nutzen dieselben Werkzeuge wie der eingebaute Chat und dieselben Freigaben.

## Was du brauchst {#voraussetzungen}

- Die Adresse des MCP-Servers: `<CON10ER_PUBLIC_URL>/mcp`, etwa `https://con10er.example.com/mcp`. Sie steht auch unter **Einstellungen › KI-Assistent › Verbindung**.
- Ein **Dienstkonto** mit der Rolle **Assistent**. Clients mit OAuth-Anmeldung (zum Beispiel Claude auf claude.ai) wählen es beim Verbinden aus; allen anderen gibst du ein **API-Token** davon. Persönliche Tokens lehnt der MCP-Server ab.

## Claude (claude.ai) per OAuth {#oauth}

Claude auf claude.ai, in der Desktop-App und auf dem Handy verbindet sich per **OAuth**: Du trägst nur die Adresse ein und meldest dich dann bei CON10ER an. Ein Token brauchst du dafür nicht.

1. Öffne in Claude **Einstellungen › Konnektoren** und klicke auf **Benutzerdefinierten Konnektor hinzufügen**.
2. Gib einen Namen ein, etwa `CON10ER`, und als URL nur die Adresse des MCP-Servers, zum Beispiel `https://con10er.example.com/mcp`. Keine Header, kein Token.
3. Wähle in den erweiterten Einstellungen als Anmeldemethode **OAuth** und als Client **OAuth-Client von Claude (CIMD)**. Client-ID und Client-Secret bleiben leer.
4. Klicke auf **Hinzufügen** und dann auf **Verbinden**. Claude öffnet CON10ER im Browser.
5. Melde dich an wie gewohnt: Passwort mit zweitem Faktor, Passkey oder über deinen Identitätsanbieter.
6. Auf der Zustimmungsseite prüfst du, **wer** fragt (Adresse des Clients, bei Claude `claude.ai`) und **wohin** es danach weitergeht (bei Claude ebenfalls `claude.ai`). Wähle das **Dienstkonto** mit der Rolle Assistent, unter dem Claude arbeiten soll, oder lege direkt ein neues an. Dann klickst du auf **Zugriff erlauben**.
7. Der Browser kehrt zu Claude zurück, und der Konnektor ist verbunden.

Zustimmen darf nur, wer Dienstkonten und Tokens verwalten darf (Recht `token:manage`). Alle anderen sehen die Anfrage, können sie aber nur ablehnen.

Was dabei gilt:

- Claude arbeitet **genau wie ein API-Token des gewählten Dienstkontos**: dieselben Rechte und Rollenbindungen, derselbe Mandant, dieselben Freigaben. Lesen geht sofort; jede Änderung wird eine Freigabe-Anfrage. Unter den Tokens des Dienstkontos erscheint dafür ein Eintrag „OAuth: Claude (claude.ai)“, im Audit-Log steht bei jeder Aktion der OAuth-Client.
- Zugriffstokens gelten eine Stunde und gelten nur für `/mcp`, nicht für die REST-API. Claude erneuert sie selbst. Wird der Zugriff 30 Tage nicht genutzt, endet er; dann verbindest du neu.
- Unter **Einstellungen › KI-Assistent › Verbundene Clients** siehst du alle per OAuth verbundenen Clients mit Dienstkonto, Zustimmung und letzter Nutzung. **Widerrufen** trennt einen Client sofort. Der **Not-Aus** sperrt auch OAuth-Clients.

Damit das klappt, muss `CON10ER_PUBLIC_URL` die öffentliche HTTPS-Adresse sein, unter der Claude deinen Server aus dem Internet erreicht. Dein Server ruft beim Verbinden die Beschreibung des Clients (Client ID Metadata Document) von claude.ai ab und braucht dafür ausgehend HTTPS.

> [!HINWEIS]
> Auch Claude Code kann sich per OAuth anmelden: Füge den Server ohne `--header` hinzu (`claude mcp add --transport http con10er https://con10er.example.com/mcp`) und starte die Anmeldung in Claude Code mit `/mcp`. Die Antwort geht dann an ein Programm auf deinem Rechner (localhost); die Zustimmungsseite warnt deshalb. Erlaube den Zugriff nur, wenn du die Anmeldung gerade selbst gestartet hast.

## Dienstkonto und Token anlegen {#token}

Für Clients ohne OAuth-Anmeldung (oder wenn du lieber mit einem festen Token arbeitest):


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
| 401 | Token fehlt, ist abgelaufen oder widerrufen. Bei OAuth meldet sich der Client dann neu an. |
| „Verbindung nicht möglich“ beim Verbinden per OAuth | Die Beschreibung des Clients ist nicht abrufbar oder ungültig, oder die Rücksprungadresse gehört nicht zum Client. CON10ER leitet dann nicht weiter. Starte die Verbindung im Client neu. |
| „Du darfst keine Clients verbinden“ | Dir fehlt das Recht `token:manage`. |
| 403 „only API tokens of service accounts“ | Das Token gehört zu einer Person, nicht zu einem Dienstkonto. |
| 403 „cross-origin“ | Ein Browser ruft `/mcp` von einer fremden Seite auf; das ist gesperrt. |
| 429 | Mehr als `CON10ER_MCP_RATE_LIMIT` Anfragen pro Minute (Standard 120). |
| 503 „kill switch“ | Der Assistent ist per Not-Aus gesperrt. |
