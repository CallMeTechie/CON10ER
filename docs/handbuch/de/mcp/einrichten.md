---
title: Claude Code, Codex & Co. per MCP verbinden
summary: Verbinde externe KI-Clients über den MCP-Server unter /mcp – Claude per OAuth-Anmeldung, andere Clients mit dem Token eines Dienstkontos mit der Rolle Assistent.
order: 10
related: [mcp/werkzeuge, mcp/rest-api, zugriff/dienstkonten-und-tokens, assistent/freigaben]
open_in: /settings/server/ai
open_in_label: KI-Anbindung
keywords: [mcp, model context protocol, claude, claude.ai, konnektor, oauth, cimd, claude code, claude desktop, codex, cursor, client, /mcp, token, dienstkonto, verbinden, verbundene clients]
updated: 0.4.1
questions: Wie verbinde ich Claude Code mit CON10ER? | Wie verbinde ich Claude (claude.ai) per OAuth? | Welche Rechte bekommt ein MCP-Client?
---

Über **MCP** (Model Context Protocol) können KI-Clients wie Claude Code, Claude Desktop oder Codex CON10ER bedienen. Sie nutzen dieselben Werkzeuge wie der eingebaute Chat und dieselben Freigaben.

## Was du brauchst {#voraussetzungen}

- Die Adresse des MCP-Servers: `<CON10ER_PUBLIC_URL>/mcp`, etwa `https://con10er.example.com/mcp`. Sie steht auch unter **Einstellungen › Server › KI-Anbindung**.
- Sonst nichts: Den Zugang für jeden Client legt CON10ER selbst an. Was alle Clients dürfen, stellst du einmal unter **Einstellungen › Server › KI-Anbindung › Was darf der Assistent höchstens?** ein: **Nur lesen** oder **Lesen und Änderungen vorschlagen** (Standard), auf Wunsch nur für bestimmte Hosts.

## Claude (claude.ai) per OAuth {#oauth}

Claude auf claude.ai, in der Desktop-App und auf dem Handy verbindet sich per **OAuth**: Du trägst nur die Adresse ein und meldest dich dann bei CON10ER an. Ein Token brauchst du dafür nicht.

1. Öffne in Claude **Einstellungen › Konnektoren** und klicke auf **Benutzerdefinierten Konnektor hinzufügen**.
2. Gib einen Namen ein, etwa `CON10ER`, und als URL nur die Adresse des MCP-Servers, zum Beispiel `https://con10er.example.com/mcp`. Keine Header, kein Token.
3. Wähle in den erweiterten Einstellungen als Anmeldemethode **OAuth** und als Client **OAuth-Client von Claude (CIMD)**. Client-ID und Client-Secret bleiben leer.
4. Klicke auf **Hinzufügen** und dann auf **Verbinden**. Claude öffnet CON10ER im Browser.
5. Melde dich an wie gewohnt: Passwort mit zweitem Faktor, Passkey oder über deinen Identitätsanbieter.
6. Auf der Zustimmungsseite prüfst du, **wer** fragt (Adresse des Clients, bei Claude `claude.ai`) und **wohin** es danach weitergeht (bei Claude ebenfalls `claude.ai`). Die Seite nennt die Rechte aus „Was darf der Assistent höchstens?“. Klicke auf **Zugriff erlauben**.
7. Der Browser kehrt zu Claude zurück, und der Konnektor ist verbunden.

Zustimmen darf nur, wer Dienstkonten und Tokens verwalten darf (Recht `token:manage`). Alle anderen sehen die Anfrage, können sie aber nur ablehnen.

Was dabei gilt:

- Claude bekommt beim ersten Verbinden automatisch einen eigenen Zugang (intern ein Dienstkonto `claude` mit der Rolle Assistent); verbindest du Claude erneut, nutzt CON10ER ihn wieder. Lesen geht sofort; jede Änderung wird eine Freigabe-Anfrage. Im Audit-Log steht bei jeder Aktion der Client. Wer ein anderes Konto will, wählt es auf der Zustimmungsseite unter **Erweitert**.
- Zugriffstokens gelten eine Stunde und gelten nur für `/mcp`, nicht für die REST-API. Claude erneuert sie selbst. Wird der Zugriff 30 Tage nicht genutzt, endet er; dann verbindest du neu.
- Unter **Einstellungen › Server › KI-Anbindung** stehen bei **Verbundene Clients** alle verbundenen Programme mit Zustimmung und letzter Nutzung. **Trennen** beendet den Zugriff sofort. Der **Not-Aus** sperrt auch OAuth-Clients.

Damit das klappt, muss `CON10ER_PUBLIC_URL` die öffentliche HTTPS-Adresse sein, unter der Claude deinen Server aus dem Internet erreicht. Dein Server ruft beim Verbinden die Beschreibung des Clients (Client ID Metadata Document) von claude.ai ab und braucht dafür ausgehend HTTPS.

> [!HINWEIS]
> Auch Claude Code kann sich per OAuth anmelden: Füge den Server ohne `--header` hinzu (`claude mcp add --transport http con10er https://con10er.example.com/mcp`) und starte die Anmeldung in Claude Code mit `/mcp`. Die Antwort geht dann an ein Programm auf deinem Rechner (localhost); die Zustimmungsseite warnt deshalb. Erlaube den Zugriff nur, wenn du die Anmeldung gerade selbst gestartet hast.

## Claude Code, Codex und Cursor: Zugang erstellen {#token}

Programme ohne OAuth-Anmeldung bekommen einen Zugang mit Token. Auch den legt CON10ER an:

1. Öffne **Einstellungen › Server › KI-Anbindung** und wähle unter **Mit Claude, Codex & Co. verbinden** dein Programm: **Claude Code**, **Codex**, **Cursor** oder **Anderes**.
2. Klicke auf **Zugang für ein Programm erstellen**.
3. Kopiere den fertigen Befehl bzw. die Konfiguration. Adresse und Token sind schon eingesetzt. Das Token steht nur dieses eine Mal im Klartext da.

Der Zugang gilt 90 Tage. Sieben Tage vorher meldet CON10ER das über die Benachrichtigungen (Ereignis `assistant.access.expiring`); dann erstellst du einfach einen neuen. Automatisch angelegte Konten, die 30 Tage keinen gültigen Zugang mehr haben, räumt CON10ER still auf (im Audit-Log als `assistant.access.cleanup`).

Von Hand geht es weiterhin: Unter **Erweitert** bzw. **Einstellungen › Mandant › Benutzer & Rollen › Dienstkonten** legst du ein Dienstkonto mit der Rolle **Assistent** an, erzeugst ein Token und beschränkst das Konto bei Bedarf mit Rollenbindungen. Persönliche Tokens lehnt der MCP-Server ab.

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
