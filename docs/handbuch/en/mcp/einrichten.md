---
title: Connect Claude Code, Codex & co. over MCP
summary: Connect external AI clients through the MCP server at /mcp – Claude with OAuth sign-in, other clients with the token of a service account with the Assistant role.
order: 10
related: [mcp/werkzeuge, mcp/rest-api, zugriff/dienstkonten-und-tokens, assistent/freigaben]
open_in: /settings/server/ai
open_in_label: AI connection
keywords: [mcp, model context protocol, claude, claude.ai, connector, oauth, cimd, claude code, claude desktop, codex, cursor, client, /mcp, token, service account, connect, connected clients]
updated: 0.4.1
questions: How do I connect Claude Code to CON10ER? | How do I connect Claude (claude.ai) with OAuth? | Which permissions does an MCP client get?
---

Over **MCP** (Model Context Protocol), AI clients such as Claude Code, Claude Desktop or Codex can operate CON10ER. They use the same tools as the built-in chat and the same approvals.

## What you need {#voraussetzungen}

- The address of the MCP server: `<CON10ER_PUBLIC_URL>/mcp`, for example `https://con10er.example.com/mcp`. It is also shown under **Settings › Server › AI connection**.
- Nothing else: CON10ER creates the access for each client itself. What all clients may do, you set once under **Settings › Server › AI connection › What may the assistant do at most?**: **Read only** or **Read and propose changes** (default), optionally only for certain hosts.

## Claude (claude.ai) with OAuth {#oauth}

Claude on claude.ai, in the desktop app and on mobile connects with **OAuth**: you only enter the address and then sign in to CON10ER. You don't need a token for this.

1. In Claude, open **Settings › Connectors** and click **Add custom connector**.
2. Enter a name such as `CON10ER` and, as URL, only the address of the MCP server, for example `https://con10er.example.com/mcp`. No headers, no token.
3. In the advanced settings choose **OAuth** as sign-in method and **Claude's OAuth client (CIMD)** as client. Leave client ID and client secret empty.
4. Click **Add** and then **Connect**. Claude opens CON10ER in the browser.
5. Sign in as usual: password with second factor, passkey or through your identity provider.
6. On the consent page you check **who** asks (address of the client, for Claude `claude.ai`) and **where** you continue afterwards (for Claude also `claude.ai`). The page names the rights from “What may the assistant do at most?”. Click **Allow access**.
7. The browser returns to Claude, and the connector is connected.

Only people who may manage service accounts and tokens (permission `token:manage`) can consent. Everyone else sees the request but can only deny it.

What applies:

- On the first connection Claude automatically gets its own access (internally a service account `claude` with the Assistant role); if you connect Claude again, CON10ER reuses it. Reading works right away; every change becomes an approval request. The audit log names the client for every action. If you want another account, choose it on the consent page under **Advanced**.
- Access tokens are valid for one hour and only for `/mcp`, not for the REST API. Claude renews them itself. If access is not used for 30 days, it ends; then you connect again.
- Under **Settings › Server › AI connection**, **Connected clients** lists all connected programs with consent and last use. **Disconnect** ends access at once. The **kill switch** blocks OAuth clients, too.

For this to work, `CON10ER_PUBLIC_URL` must be the public HTTPS address at which Claude reaches your server from the internet. While connecting, your server fetches the description of the client (Client ID Metadata Document) from claude.ai and needs outbound HTTPS for that.

> [!NOTE]
> Claude Code can sign in with OAuth as well: add the server without `--header` (`claude mcp add --transport http con10er https://con10er.example.com/mcp`) and start the sign-in in Claude Code with `/mcp`. The answer then goes to a program on your computer (localhost), so the consent page shows a warning. Only allow access if you started the sign-in yourself just now.

## Claude Code, Codex and Cursor: create access {#token}

Programs without OAuth sign-in get an access with a token. CON10ER creates that, too:

1. Open **Settings › Server › AI connection** and pick your program under **Connect Claude, Codex & co.**: **Claude Code**, **Codex**, **Cursor** or **Other**.
2. Click **Create access for a program**.
3. Copy the ready command or configuration. Address and token are already filled in. The token is shown in plain text only this once.

The access is valid for 90 days. Seven days before, CON10ER tells you through notifications (event `assistant.access.expiring`); then simply create a new one. Accounts CON10ER created on its own that have had no valid access for 30 days are removed quietly (audit log: `assistant.access.cleanup`).

The manual way still works: under **Advanced** or **Settings › Tenant › Users & roles › Service accounts** you create a service account with the **Assistant** role, create a token and limit the account with role bindings if needed. The MCP server rejects personal tokens.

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
| 401 | The token is missing, expired or revoked. With OAuth the client then signs in again. |
| “Connection not possible” while connecting with OAuth | The description of the client cannot be fetched or is invalid, or the redirect address does not belong to the client. CON10ER does not redirect then. Restart the connection in the client. |
| “You may not connect clients” | You lack the permission `token:manage`. |
| 403 “only API tokens of service accounts” | The token belongs to a person, not a service account. |
| 403 “cross-origin” | A browser calls `/mcp` from a foreign page; that is blocked. |
| 429 | More than `CON10ER_MCP_RATE_LIMIT` requests per minute (default 120). |
| 503 “kill switch” | The assistant is locked by the kill switch. |
