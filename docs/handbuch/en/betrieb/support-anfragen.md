---
title: Support requests
summary: Ask for help right inside CON10ER – the request travels up level by level (administrators, provider, operator) and, if needed, to the vendor. Every level sees only its part.
order: 95
related: [betrieb/fernsupport, mandanten/ansicht-uebernehmen, mandanten/provider, betrieb/benachrichtigungen]
open_in: /help/requests
open_in_label: Requests
keywords: [request, support, ticket, help, support inbox, hand on, vendor, escalation, internal note, support bundle]
questions: How do I ask for support?|Who sees my request?|How do I hand a request to the vendor?|Who sees internal notes?
updated: 0.6.0
---

When something does not work, ask under **Help & support › Requests**. You need not know who is responsible: the request goes to your administrators first and on from there if they cannot help.

## Asking {#stellen}

1. Choose **what it is about** (access & permissions, containers & stacks, backups, other) and enter a **subject**.
2. Under **Concerns** you can name the stack, the backup job or anything else – it helps your administrators find the place quickly.
3. Write your **message**, choose **how urgent** it is and attach files if needed (at most 10 MB each).
4. **Send what I see right now** adds the page you had open last, the version and the last error messages – without passwords.

**Who helps you?** on the right shows where your request goes. You get answers in the request and in the inbox (bell); whether also by e-mail, you choose under **Settings › My notifications › Support requests**.

## How requests travel {#ebenen}

A request goes up level by level:

| Level | Who | Where |
|---|---|---|
| User | whoever asks | Help & support › Requests |
| Tenant administrator | the tenant's administrators | Help & support › Support inbox |
| Provider | the provider's administrators (for sub-tenants) | Support inbox |
| Operator | the operators of the server | Support inbox |
| Vendor | CON10ER at con10er.com | only through the operator |

Levels that do not exist are skipped: a tenant without a provider goes straight to the operator, requests from the tenant "Standard" go to the operator. If the provider also runs the server (e.g. NetHost operates it itself), that is one level. If an administrator asks, the request goes to the level above them.

In the **Support inbox** administrators see the requests that reached their level, coloured by level: tenant indigo, provider purple, server orange, with the vendor red. There you can answer, write an **internal note**, check with **Take over view** what the person sees (the reason is prefilled with the request number), **hand the request on** to the next level or **back** to the level below.

## Who sees what {#sichtbarkeit}

- **Answers** to the person who asked are seen by every level of the request.
- What you write when **handing on** is seen only by the level that gets the request and those above. Lower levels only see "… handed the request on".
- **Internal notes** stay on their level – visible neither below nor above. When handing on you can pick single notes that go along.
- Answers of the vendor are first seen only by the operator, who decides with **Pass on to …** what goes down.

## Handing to the vendor {#hersteller}

Only the **operator** (licence holder) hands requests to the vendor, and only with a paid licence (Pro, Provider, Operator). Under **Hand to the vendor** you choose what goes along:

- the **history** (internal notes only when picked one by one),
- the **support bundle** of this server (logs, status, configuration without secrets; check it first with **View**),
- whether the **names** of the people go along – otherwise they are replaced ("User of tenant A"),
- **attachments** (they go into the support bundle),
- the **priority** and whether the lower levels learn that the vendor was called in.

The server sends the request with the licence key and the installation ID to con10er.com. If the shop cannot be reached, it tries again later with the same key – no duplicate request is created. The request then is **With the vendor**. The server fetches answers every minute; they appear with a red frame. **Message to CON10ER** sends further information.

If the vendor asks for **remote support**, the request shows **Grant access**. The button opens **Help & support › Remote support** with the vendor's suggestion (duration, scope, tenant) – you grant it yourself. Afterwards you send the support code back into the request with one click. Nobody gets in without your grant.

## Community and offline {#offline}

With the Community edition and on servers without internet there is no hand-over to the vendor. **Hand to the vendor** then shows the support page, the e-mail address and **Download support bundle** – you can attach the bundle there.

## Retention {#aufbewahrung}

Requests without activity are deleted after **2 years**, attachments after **90 days**, support bundles after **30 days** (the request then shows that the file was deleted). Attachments and support bundles are stored encrypted on the server. Every hand-over, note and download is in the audit log.
