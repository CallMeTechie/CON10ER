---
title: Connect Claude Code, Codex & co. over MCP
summary: Connect external AI clients through the MCP server at /mcp – Claude with OAuth sign-in, other clients with the token of a service account with the Assistant role.
order: 10
related: [mcp/werkzeuge, mcp/rest-api, zugriff/dienstkonten-und-tokens, assistent/freigaben]
open_in: /settings?tab=assistant
open_in_label: Settings › AI assistant
keywords: [mcp, model context protocol, claude, claude.ai, connector, oauth, cimd, claude code, claude desktop, codex, cursor, client, /mcp, token, service account, connect, connected clients]
updated: 0.4.1
questions: How do I connect Claude Code to CON10ER? | How do I connect Claude (claude.ai) with OAuth? | Which permissions does an MCP client get?
---

Over **MCP** (Model Context Protocol), AI clients such as Claude Code, Claude Desktop or Codex can operate CON10ER. They use the same tools as the built-in chat and the same approvals.

## What you need {#voraussetzungen}

- The address of the MCP server: `<CON10ER_PUBLIC_URL>/mcp`, for example `https://con10er.example.com/mcp`. It is also shown under **Settings › AI assistant › Connection**.
- A **service account** with the **Assistant** role. Clients with OAuth sign-in (for example Claude on claude.ai) choose it while connecting; all others get an **API token** of it. The MCP server rejects personal tokens.

## Claude (claude.ai) with OAuth {#oauth}

Claude on claude.ai, in the desktop app and on mobile connects with **OAuth**: you only enter the address and then sign in to CON10ER. You don't need a token for this.

1. In Claude, open **Settings › Connectors** and click **Add custom connector**.
2. Enter a name such as `CON10ER` and, as URL, only the address of the MCP server, for example `https://con10er.example.com/mcp`. No headers, no token.
3. In the advanced settings choose **OAuth** as sign-in method and **Claude's OAuth client (CIMD)** as client. Leave client ID and client secret empty.
4. Click **Add** and then **Connect**. Claude opens CON10ER in the browser.
5. Sign in as usual: password with second factor, passkey or through your identity provider.
6. On the consent page you check **who** asks (address of the client, for Claude `claude.ai`) and **where** you continue afterwards (for Claude also `claude.ai`). Choose the **service account** with the Assistant role that Claude should work as, or create a new one right there. Then click **Allow access**.
7. The browser returns to Claude, and the connector is connected.

Only people who may manage service accounts and tokens (permission `token:manage`) can consent. Everyone else sees the request but can only deny it.

What applies:

- Claude works **exactly like an API token of the chosen service account**: the same permissions and role bindings, the same tenant, the same approvals. Reading works right away; every change becomes an approval request. Among the tokens of the service account an entry “OAuth: Claude (claude.ai)” appears for it, and the audit log names the OAuth client for every action.
- Access tokens are valid for one hour and only for `/mcp`, not for the REST API. Claude renews them itself. If access is not used for 30 days, it ends; then you connect again.
- Under **Settings › AI assistant › Connected clients** you see all clients connected with OAuth, with service account, consent and last use. **Revoke** disconnects a client at once. The **kill switch** blocks OAuth clients, too.

For this to work, `CON10ER_PUBLIC_URL` must be the public HTTPS address at which Claude reaches your server from the internet. While connecting, your server fetches the description of the client (Client ID Metadata Document) from claude.ai and needs outbound HTTPS for that.

> [!NOTE]
> Claude Code can sign in with OAuth as well: add the server without `--header` (`claude mcp add --transport http con10er https://con10er.example.com/mcp`) and start the sign-in in Claude Code with `/mcp`. The answer then goes to a program on your computer (localhost), so the consent page shows a warning. Only allow access if you started the sign-in yourself just now.

## Create service account and token {#token}

For clients without OAuth sign-in (or if you prefer a fixed token):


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
| 401 | The token is missing, expired or revoked. With OAuth the client then signs in again. |
| “Connection not possible” while connecting with OAuth | The description of the client cannot be fetched or is invalid, or the redirect address does not belong to the client. CON10ER does not redirect then. Restart the connection in the client. |
| “You may not connect clients” | You lack the permission `token:manage`. |
| 403 “only API tokens of service accounts” | The token belongs to a person, not a service account. |
| 403 “cross-origin” | A browser calls `/mcp` from a foreign page; that is blocked. |
| 429 | More than `CON10ER_MCP_RATE_LIMIT` requests per minute (default 120). |
| 503 “kill switch” | The assistant is locked by the kill switch. |
