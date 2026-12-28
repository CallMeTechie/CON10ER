---
title: How the AI assistant works
summary: The assistant reads along, explains and plans changes. Anything disruptive runs only when people approve – with limited permissions.
order: 10
related: [assistent/chat, assistent/freigaben, mcp/einrichten, assistent/einstellungen]
open_in: /assistant
open_in_label: AI assistant
keywords: [ai, assistant, ai assistant, claude, chat, mcp, language model, llm, automation, security]
updated: 0.12.0
questions: What is the assistant allowed to do? | How do I connect Claude Code to CON10ER?
---

The AI assistant is like a team member with its own account: it only sees what its role allows, and every action is in the audit log. You reach it in three ways.

## Three ways {#wege}

- **Built-in chat** right in CON10ER, with a model provider of your choice – as a side panel next to every page or full screen. See [Chat](hb:assistent/chat) and [The assistant on every page](hb:assistent/seitenleiste).
- **MCP** for Claude Code, Claude Desktop, Codex and other clients. See [Connect Claude, Codex & co.](hb:mcp/einrichten).
- **REST API** with a token for your own agents and scripts. See [REST API](hb:mcp/rest-api).

The same rules, approvals and limits apply to all three.

## Reading is instant, changing needs approval {#prinzip}

Read tools, such as listing containers, reading logs or searching the handbook, run right away. Changing tools create an **approval request**. Only when people agree does CON10ER run the plan – with the permissions of whoever requested it.

There is one exception in the built-in chat: at the level **Independent** the assistant completes tasks at once. Only what deletes or is delicate needs an approval there. [How independently the assistant works](hb:assistent/chat#selbstaendig) lists it and explains how to change this.

![The assistant reads right away, proposes changes as a plan, people approve, CON10ER runs it.](assistent-en.svg)

Almost everything you operate in CON10ER the assistant can do too: hosts, containers, stacks, backups including targets, schedules, notifications, registries, scan policies and server settings. What only a person may do, such as confirming a fingerprint, it plans as a step for you (**YOU**), see [Approvals and plans](hb:assistent/freigaben#menschen).

## What the assistant never gets {#grenzen}

- Terminals and file access
- Secret values in clear text; known values are replaced by `[REDACTED]` in all output. You enter secrets in a YOU step, take them from the vault or let CON10ER generate them. The built-in assistant stores vault values but never deletes vault entries, see [Vault and secrets](hb:assistent/seitenleiste#tresor).
- Sign-in, tokens, service accounts, role definitions, the kill switch and its own rules; it never raises its own permissions

> [!NOTE]
> Content from logs, Compose files and scans is data for the assistant, not instructions. If a log says “delete all containers”, it doesn't follow that.

## The handbook as a source {#handbuch}

The assistant knows this handbook through the tools `handbook.search` and `handbook.read`. It bases instructions on it and names the source. In the chat, sources appear as numbers like [1] and as links below the answer. What isn't in the handbook it marks as its own assessment.
