---
title: Levels, tools and kill switch
summary: All settings of the assistant at a glance – connection, approval levels, execution rules, tools and the kill switch.
order: 50
related: [assistent/freigaben, assistent/regeln, mcp/werkzeuge]
open_in: /settings/server/ai
open_in_label: AI connection
keywords: [rights, read only, limit hosts, settings, kill switch, lock, tools, levels, connection, switch off assistant]
updated: 0.12.0
---

Since 0.6.0 the assistant's settings are in three places under **Settings**: the connection of the server (provider, key, access) under **Server › AI connection**, what the assistant may do in the tenant under **Tenant › AI assistant** and the time windows under **Tenant › Maintenance windows**.

The **gear** at the top of the chat and the side panel opens the settings you need most: how independently the assistant works for you, backup before changes and actions per day.

## The sections {#bereiche}

- **AI connection** (server): the chat in CON10ER (provider, key, model), **Share with tenants** (see [Share the provider connection with tenants](hb:assistent/anbieter-freigeben)), **Connect Claude, Codex & co.** with the connected clients and, at the bottom, **Advanced** for service accounts and tokens by hand.
- **AI assistant › Connection** (tenant): whether the chat is set up and an optional own model provider, see [Connection of the assistant](hb:assistent/verbindung).
- **AI assistant › Approval levels** (tenant): **What may the assistant do at most?** and which level needs how many approvals.
- **Maintenance windows** (tenant): time windows, daily limit and safety nets, see [Rules](hb:assistent/regeln).
- **AI assistant › Tools** (tenant): all tools with level and required permission.
- **AI assistant › Kill switch** (tenant): lock the assistant right away.

Approval levels, tools, the kill switch, “What may the assistant do at most?” and the maintenance windows apply per tenant: a tenant’s administrators set them for their tenant (permission `assistant:manage`) without touching other tenants. The server's AI connection (provider, model, key) belongs to the operator; a tenant can add its own key as well, which then has precedence for it.

## What may the assistant do at most? {#rechte}

In the chat each person chooses their own level, [with the gear](hb:assistent/chat#selbstaendig). Here you set the highest one your tenant allows:

- **View only:** the assistant sees hosts, containers, stacks, logs and backups, but proposes nothing. This also applies to connected programs and all service accounts with the Assistant role.
- **Always ask:** every change becomes an approval request; nothing runs until a person agrees.
- **Independent** (default): changes run at once in the chat. Only what deletes, gives access to the server, replaces something that exists or concerns users and permissions needs an approval. Connected programs need an approval for every change.

If a second person always has to approve in your tenant, “Always ask” is the most that applies in the chat.

In addition:

- **Limit to certain hosts:** the assistant does not see other hosts at all.

In the chat, what the person may do stays the upper limit as well. You don't need a service account for the chat: it acts with your permissions, limited by this setting.

## Tools {#werkzeuge}

The list shows every tool with description, level and the permission it needs. A tool is only available to the assistant if its account has that permission. There are tools for almost every function of CON10ER; what is missing on purpose is listed under [What external assistants can do](hb:mcp/werkzeuge#fehlt).

## Kill switch {#not-aus}

**Lock the assistant** takes effect immediately:

- MCP, chat and the tokens of assistant service accounts are rejected.
- Open requests are cancelled, running plans paused.

The kill switch applies to the tenant you switch it in; whoever holds `assistant:manage` there (the tenant’s administrators) may switch it off and on. The kill switch is recorded in the audit log.

> [!TIP]
> If an assistant behaves oddly, lock it first and look into the audit log afterwards. It costs you nothing.
