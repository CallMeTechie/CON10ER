---
title: The built-in chat
summary: Set up a model provider and chat right in CON10ER. The assistant acts with your permissions, limited to the Assistant role.
order: 20
related: [assistent/ueberblick, assistent/freigaben, assistent/einstellungen]
open_in: /assistant
open_in_label: AI assistant
keywords: [chat, provider, model, api key, anthropic, messages api, own endpoint, sources, conversation]
updated: 0.14.0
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
- Ask for changes. The assistant carries them out at once; only for delicate ones it creates a **plan** that you approve in the chat, see [Approvals and plans](hb:assistent/freigaben). How independently it works is [up to you](#selbstaendig).

The assistant doesn't ask whether it should look something up or create a plan: it does it. It only asks back when it lacks a detail it cannot find out itself. When a plan has run, it checks the result on its own and reports briefly; the conversation has to be open for that.

The chat is also a side panel next to every page – with the same conversation, the context of the page and plans you follow live: [The assistant on every page](hb:assistent/seitenleiste).

Earlier conversations are listed with their date under **History** next to the chat, on a phone in the menu at the top right. A click opens them again; the link in the address bar leads back to the same place later.

Above the answer you see which tools the assistant read. A click shows the output.

## How independently the assistant works {#selbstaendig}

The **gear** at the top of the chat and the side panel opens the AI settings. There you choose a level for yourself:

- **View only:** it looks things up and explains, but changes nothing and creates no plans.
- **Always ask:** every change becomes a plan that runs only after an approval.
- **Independent** (default): it completes tasks on its own, including installing, deploying, restarting and setting up addresses with DNS. Then it checks that everything runs.

CON10ER decides by fixed rules whether something runs without asking, never the language model. **You still need to approve** when a step

- **deletes something:** containers, stacks, volumes, images, backups, routes, DNS records or secrets, also “down” and restoring a backup;
- **gives access to the server:** a container with `privileged`, host network, Docker socket or devices, or a folder of the host you did not name in the chat;
- **replaces something that exists:** an existing secret or a DNS record that points elsewhere;
- **uses an address you did not name,** or concerns a DNS zone in which you [did not allow new addresses](hb:assistent/app-mit-domain#ohne-freigabe);
- **concerns users, permissions, access, settings or CON10ER itself,** costs money or notifies others.

This way, text that the assistant merely reads, such as a log or a web page, cannot delete anything on your system or gain access to the server.

If a plan contains just one such step, the whole plan waits for your approval. Maintenance windows, the daily limit, the four-eyes principle and the kill switch also take precedence. If you lack the permission to approve such plans, nothing runs without asking either.

After every deploy CON10ER watches the containers: they have to run for at least 20 seconds without a restart and be healthy. If one crashes or keeps restarting, the step counts as failed and the assistant looks for the cause.

## One message per task {#nachricht}

A task often consists of several steps and plans. By email and through your notification channels you still get only **one** message when everything is finished: **Erledigt** (done) with the result or **Nicht geschafft** (failed) with the error. It is sent once nothing has happened in the conversation for a minute and a half. Whether you get it is up to you under **Settings › Personal › My notifications**.

## See what ran {#nachsehen}

What ran without asking shows up in the chat as a card **Done without asking** and in the audit log as done independently by the assistant, on your behalf. Only you change the level; the assistant cannot. Your tenant sets how far you may go, see [What may the assistant do at most?](hb:assistent/einstellungen#rechte).

These levels only apply in the built-in chat. Over MCP, with tokens and in remote support every change needs an approval.

## Your permissions {#rechte}

In the chat the assistant acts with **your** permissions, but never with more than the Assistant role allows. By default the Assistant role may manage almost everything – hosts, containers, stacks, backups, schedules, Git, registries, scan policies, notifications, HTTPS and updates – but never users, roles, tokens or sign-in providers, no terminal and no files. You can restrict the role under **Settings › Tenant › Users & roles › Roles**. Whoever has `assistant:use` (Operator and Administrator) may use the chat. Conversations without activity are deleted after `CON10ER_ASSISTANT_RETENTION_DAYS`.
