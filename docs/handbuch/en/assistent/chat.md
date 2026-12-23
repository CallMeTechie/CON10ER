---
title: The built-in chat
summary: Set up a model provider and chat right in CON10ER. The assistant acts with your permissions, limited to the Assistant role.
order: 20
related: [assistent/ueberblick, assistent/freigaben, assistent/einstellungen]
open_in: /assistant
open_in_label: AI assistant
keywords: [chat, provider, model, api key, anthropic, messages api, own endpoint, sources, conversation]
updated: 0.4.1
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
- Ask for changes. The assistant proposes a **plan** that you approve in the chat, see [Approvals and plans](hb:assistent/freigaben).

The chat is also a side panel next to every page – with the same conversation, the context of the page and plans you follow live: [The assistant on every page](hb:assistent/seitenleiste).

Earlier conversations are listed with their date under **History** next to the chat, on a phone in the menu at the top right. A click opens them again; the link in the address bar leads back to the same place later.

Above the answer you see which tools the assistant read. A click shows the output.

## Your permissions {#rechte}

In the chat the assistant acts with **your** permissions, but never with more than the Assistant role allows. By default the Assistant role may manage almost everything – hosts, containers, stacks, backups, schedules, Git, registries, scan policies, notifications, HTTPS and updates – but never users, roles, tokens or sign-in providers, no terminal and no files. Every change is a plan you approve. You can restrict the role under **Settings › Tenant › Users & roles › Roles**. Whoever has `assistant:use` (Operator and Administrator) may use the chat. Conversations without activity are deleted after `CON10ER_ASSISTANT_RETENTION_DAYS`.
