---
title: Service accounts and API tokens
summary: Programs, scripts and AI assistants sign in with API tokens. Service accounts are accounts for programs only, with their own role.
order: 20
related: [mcp/einrichten, mcp/rest-api, zugriff/benutzer-und-rollen]
open_in: /settings/tenant/users?tab=service-accounts
open_in_label: Users & roles › Service accounts
keywords: [service account, api token, token, c10t, bearer, automation, expiry, limit permissions]
updated: 0.4.3
---

A **service account** is a user for programs only. It has no password and signs in only with **API tokens**. That way the audit log shows exactly which program did what.

## Create a service account {#anlegen}

1. Open **Settings › Tenant › Users & roles › Service accounts** and create an account, such as `backup-script` or `claude-code`. [Open in CON10ER: Service accounts](app:/settings/tenant/users?tab=service-accounts)
2. Choose the role. For AI assistants take the **Assistant** role.
3. Create a **token**. Optionally with an expiry date and limited to single permissions.
4. Copy the token right away. CON10ER shows it only once and only stores a hash.

## Use a token {#verwenden}

Tokens start with `c10t_` and are sent in a header:

```bash Terminal
curl -H "Authorization: Bearer c10t_…" https://con10er.example.com/api/v1/environments
```

How to store a token safely on a server and deploy with it is shown step by step in [Create an API token for automation and store it safely on the server](hb:zugriff/api-token-automatisierung).

## Manage tokens {#verwalten}

Under **Settings › Tenant › Users & roles › API tokens** you see all tokens with last use and expiry. Revoke tokens you no longer need. Personal tokens for your own account are under **Settings › Personal › My API access**. For programs, service accounts are better, because they aren't tied to a person.

> [!WARNING]
> A token is a password. Never put it into a Git repository, and give tokens an expiry date.

Whoever has `token:manage` may manage them.
