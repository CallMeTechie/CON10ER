---
title: The built-in chat
summary: Set up a model provider and chat right in CON10ER. The assistant acts with your permissions, limited to the Assistant role.
order: 20
related: [assistent/ueberblick, assistent/freigaben, assistent/einstellungen]
open_in: /assistant
open_in_label: AI assistant
keywords: [chat, provider, model, api key, anthropic, messages api, own endpoint, sources, conversation]
updated: 0.12.0
questions: Which containers are not running right now? | How do I back up the CON10ER database to my storage box?
---

In the **built-in chat** you ask the assistant in plain language, for example “Why did the container shop-api crash yesterday?”.

## Set up a provider {#einrichten}

1. Open **Settings › Server › AI connection**. [Open in CON10ER: AI connection](app:/settings/server/ai)
2. At the built-in chat click **Configure provider**.
3. Enter the address of an Anthropic-compatible Messages API (default `https://api.anthropic.com`) or your own endpoint.
4. At **Model**, click **Load models** and pick one from the list; the newest are at the top. CON10ER asks the provider for the list with your key (`/v1/models`). If the provider offers no list, enter the model by hand as the provider names it. Without a model the chat stays off.
5. Enter the **API key**. It is stored encrypted and never shown again.

You allow model providers in private networks, such as your own proxy in the LAN, with `CON10ER_ASSISTANT_ALLOW_PRIVATE=true`.

## Working with the chat {#nutzen}

- Ask about your hosts, containers, stacks, scans, jobs and backups.
- Let it explain how things work. The assistant searches the handbook and names sources.
- Ask for changes. The assistant does harmless things at once; for everything else it creates a **plan** that you approve in the chat, see [Approvals and plans](hb:assistent/freigaben). How independently it works is [up to you](#selbstaendig).

The assistant doesn't ask whether it should look something up or create a plan: it does it. It only asks back when it lacks a detail it cannot find out itself. When a plan has run, it checks the result on its own and reports briefly; the conversation has to be open for that.

The chat is also a side panel next to every page – with the same conversation, the context of the page and plans you follow live: [The assistant on every page](hb:assistent/seitenleiste).

Earlier conversations are listed with their date under **History** next to the chat, on a phone in the menu at the top right. A click opens them again; the link in the address bar leads back to the same place later.

Above the answer you see which tools the assistant read. A click shows the output.

## How independently the assistant works {#selbstaendig}

The **gear** at the top of the chat and the side panel opens the AI settings. There you choose a level for yourself:

- **View only:** it looks things up and explains, but changes nothing and creates no plans.
- **Always ask:** every change becomes a plan that runs only after an approval.
- **Independent** (default): it does harmless things at once, everything else stays a plan with an approval.

There is no level that allows everything without asking. CON10ER decides what is harmless by a fixed list, never the language model. Only these run without asking:

| Action | Only if |
|---|---|
| Scan an image for vulnerabilities | the image is already on the host |
| Check configuration, secrets, host, SBOM or Kubernetes | the check costs nothing, uses up no limited quota and the image is already on the host |
| Pull an image again | the host has pulled exactly this address with this tag before |
| Look for new image versions | always |
| Start a backup of an existing policy | the policy stops no containers, runs no commands and has not run within the last hour |
| Start a container | it is stopped |
| Check after a deploy whether the stack is healthy | nothing is rolled back |

There is one fixed procedure on top: it sets up a **new app under a new address** on its own if you allowed that for the DNS zone. [Let the assistant set up an app under a domain](hb:assistent/app-mit-domain#ohne-freigabe) lists the conditions.

If a plan contains just one other step, the whole plan waits for your approval. Maintenance windows, the daily limit, the four-eyes principle and the kill switch also take precedence. If you lack the permission to approve such plans, nothing runs without asking either.

What ran without asking shows up in the chat as a card **Done without asking** and in the audit log as done independently by the assistant, on your behalf. Only you change the level; the assistant cannot. Your tenant sets how far you may go, see [What may the assistant do at most?](hb:assistent/einstellungen#rechte).

These levels only apply in the built-in chat. Over MCP, with tokens and in remote support every change needs an approval.

## Your permissions {#rechte}

In the chat the assistant acts with **your** permissions, but never with more than the Assistant role allows. By default the Assistant role may manage almost everything – hosts, containers, stacks, backups, schedules, Git, registries, scan policies, notifications, HTTPS and updates – but never users, roles, tokens or sign-in providers, no terminal and no files. You can restrict the role under **Settings › Tenant › Users & roles › Roles**. Whoever has `assistant:use` (Operator and Administrator) may use the chat. Conversations without activity are deleted after `CON10ER_ASSISTANT_RETENTION_DAYS`.
