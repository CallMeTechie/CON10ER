---
title: Remote support
summary: CON10ER support looks directly at your server – only when you grant access, limited in time, in a red frame and you can disconnect at any time. Your server opens no port for it.
order: 100
related: [mandanten/ansicht-uebernehmen, zugriff/audit-log, betrieb/haertung]
open_in: /help/remote
open_in_label: Remote support
keywords: [remote support, fernsupport, support code, vendor support, remote maintenance, disconnect now, support.con10er.com, relay]
questions: How do I give support access?|How do I disconnect support at once?|Do I have to open a port?
updated: 0.8.0
---

Sometimes the fastest way is for CON10ER support to take a look themselves. With **remote support** you grant access for that – for an hour, a day or a week, only for the tenants you choose, and view only by default.

## Grant access {#freigeben}

Under **Help & Support › Remote support** you choose:

- **How long?** – 1 hour, 24 hours or 7 days. After that the grant ends on its own.
- **What may support do?** – **View only** (default): they see your server as you do but cannot change anything. **Allow changes**: they may e.g. restart containers; you get a message in your inbox for every change. Whether “Allow changes” is possible at all is set by the operator under Support access.
- **Which tenants?** – support sees only these. They never see the server settings.

With **Grant access** your server opens a connection to support.con10er.com and shows you a **support code** such as `C10-4827-KQ`. Give it only to CON10ER support, ideally as a reply to your ticket.

## How it works {#ablauf}

1. Your server opens an encrypted connection to support.con10er.com **itself**. You do not have to open a port or change your firewall.
2. Support signs in at the CON10ER shop, enters your code and sees your server in the browser – always with a **red frame** and the bar “Remote support at …”.
3. Your server checks itself that the sign-in really comes from the shop and lets in only the first support person with this code.
4. When the time is up or with **Disconnect now** the connection is gone.

## What support is doing right now {#live}

While support is connected, the top of the page says **Support is connected** with the person's name, the scope and the time left. Below you see live what they do: which pages they open, what was blocked, which note they left you. Everything is also in your **audit log** – as “Hersteller-Support (name)”.

## Disconnect {#trennen}

**Disconnect now** ends the connection that very moment, open logs and terminals included. **Withdraw grant** makes the code invalid before anyone uses it. When the time is up the same happens on its own. If CON10ER cannot store the end, for example because the database does not answer right now, support is out all the same: you get a message and can try again, and CON10ER also catches up by itself. Under **Earlier grants** you find every old grant with its duration and the matching part of the audit log.

## What support can never do {#grenzen}

Even with “Allow changes” these stay blocked: users, roles and API tokens, every secret value in clear text, your audit log and notification channels, the support bundle, domains and DNS, host terminals and everything that concerns the whole server.

**Vault:** With “View only” support sees just the names, purpose and usage of your vault entries. With “Allow changes” it can also create entries of the kinds token, username/password and secret, store new values (value, username and description only) and link stack secrets to entries. It never sees values in clear text, Git and registry credentials, targets and AI use stay with you, and **nothing is ever deleted in remote support** – not by its assistant either. Every change is in the audit log as “Hersteller-Support (name)”.

## For operators {#betreiber}

Under **Settings › Server › Support access** you decide whether remote support grants are possible at all (default: yes, but by operators only) and whether tenant administrators may grant it for their own tenant too (default: no). Switching remote support off disconnects every running connection at once. The row **Support connection** under Status & Diagnosis shows whether support.con10er.com is reachable.

### Support's assistant {#support-assistent}

Since 0.8.0 the support person can use their own AI assistant in remote support – the vendor's, through the vendor's provider and at the vendor's cost. Your provider key and your assistant are not used for it, and the vendor's key never reaches your server.

- The assistant has **exactly the rights of the grant**: the same tenants; with "View only" it only reads and explains, with "Allow changes" it proposes changes that the support person approves. Your rules "What may the assistant do at most?" and your tenant's kill switch apply to it too.
- Its changes are changes of support: you see them in the live log, get a message as usual and find them in the audit log as "Hersteller-Support (name)".
- It uses the vault like the support person (see [What support can never do](#grenzen)): values stay masked, it never deletes. Users, roles and everything else from there stay blocked for it as well.
