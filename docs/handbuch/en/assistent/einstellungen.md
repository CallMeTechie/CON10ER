---
title: Levels, tools and kill switch
summary: All settings of the assistant at a glance – connection, approval levels, execution rules, tools and the kill switch.
order: 50
related: [assistent/freigaben, assistent/regeln, mcp/werkzeuge]
open_in: /settings?tab=assistant
open_in_label: Settings › AI assistant
keywords: [settings, kill switch, lock, tools, levels, connection, switch off assistant]
updated: 0.2.0
---

You find the settings under **Settings › AI assistant**. They are split into five sections.

## The sections {#bereiche}

- **Connection:** MCP server, built-in chat and REST API, plus the assistant's service account.
- **Approval levels:** which level runs automatically and which needs how many approvals.
- **Execution rules:** maintenance windows, daily limit and safety nets, see [Rules](hb:assistent/regeln).
- **Tools:** all tools with level and required permission.
- **Kill switch:** lock the assistant right away.

## Tools {#werkzeuge}

The list shows every tool with description, level and the permission it needs. A tool is only available to the assistant if its account has that permission. There are tools for almost every function of CON10ER; what is missing on purpose is listed under [What external assistants can do](hb:mcp/werkzeuge#fehlt).

## Kill switch {#not-aus}

**Lock the assistant** takes effect immediately:

- MCP, chat and the tokens of assistant service accounts are rejected.
- Open requests are cancelled, running plans paused.

Only whoever has `settings:manage` may switch it on again. The kill switch is recorded in the audit log.

> [!TIP]
> If an assistant behaves oddly, lock it first and look into the audit log afterwards. It costs you nothing.
