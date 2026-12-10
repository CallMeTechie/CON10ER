---
title: Connect Claude Code, Codex & co. over MCP
summary: Connect external AI clients through the MCP server at /mcp. You need a service account with the Assistant role and a token.
order: 10
related: [mcp/werkzeuge, mcp/rest-api, zugriff/dienstkonten-und-tokens, assistent/freigaben]
open_in: /settings?tab=assistant
open_in_label: Settings › AI assistant
keywords: [mcp, model context protocol, claude code, claude desktop, codex, cursor, client, /mcp, token, service account, connect]
updated: 0.2.0
questions: How do I connect Claude Code to CON10ER? | Which permissions does an MCP client get?
---

Over **MCP** (Model Context Protocol), AI clients such as Claude Code, Claude Desktop or Codex can operate CON10ER. They use the same tools as the built-in chat and the same approvals.

## What you need {#voraussetzungen}

- The address of the MCP server: `<CON10ER_PUBLIC_URL>/mcp`, for example `https://con10er.example.com/mcp`. It is also shown under **Settings › AI assistant › Connection**.
- A **service account** with the **Assistant** role and an **API token** of it. The MCP server rejects personal tokens.

## Create service account and token {#token}

1. Open **Settings › AI assistant** and click **Create service account** under **Account and scope**. Or create it under **Access › Service accounts**.
2. Choose the **Assistant** role.
3. Create a token, ideally with an expiry date, and copy it.
4. Optional: limit the account to certain hosts with role bindings.

> [!WARNING]
> The token decides what the client may see and request. Never give a client a token with more permissions than needed, and don't put it into a repository.

## Claude Code {#claude-code}

```bash Terminal
claude mcp add --transport http con10er https://con10er.example.com/mcp \
  --header "Authorization: Bearer c10t_…"
```

Then ask in Claude Code, for example, “Which containers on web-01 are not running?”. Changes end up as approvals in CON10ER.

## Codex and other clients {#andere}

Many clients read a JSON configuration for remote MCP servers, for example Claude Desktop or Cursor:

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

For the Codex CLI you add the server to `~/.codex/config.toml`. Codex reads the token from an environment variable:

```text ~/.codex/config.toml
[mcp_servers.con10er]
url = "https://con10er.example.com/mcp"
bearer_token_env_var = "CON10ER_TOKEN"
```

Set the variable before starting Codex, for example with `export CON10ER_TOKEN=c10t_…`. The `codex mcp add` command has no option for a bearer token on HTTP servers, so add the server to the file as shown above (as documented by Codex in December 2026).

The exact keys can change between client versions; if in doubt, check your client's documentation. What always matters: transport **HTTP** (Streamable HTTP), address `/mcp` and the header `Authorization: Bearer c10t_…`.

## When it doesn't work {#probleme}

| Response | Cause |
|---|---|
| 401 | The token is missing, expired or revoked. |
| 403 “only API tokens of service accounts” | The token belongs to a person, not a service account. |
| 403 “cross-origin” | A browser calls `/mcp` from a foreign page; that is blocked. |
| 429 | More than `CON10ER_MCP_RATE_LIMIT` requests per minute (default 120). |
| 503 “kill switch” | The assistant is locked by the kill switch. |
