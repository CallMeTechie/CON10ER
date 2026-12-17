---
title: E-mail notifications
summary: Personal e-mails about requests, alarms and certificates, mandatory security notices and the system e-mail CON10ER sends them with.
order: 17
related: [zugriff/mein-konto, betrieb/benachrichtigungen, zugriff/vier-augen]
open_in: /settings?tab=account
open_in_label: My account
keywords: [notification, e-mail, system e-mail, smtp, alarm, four eyes, certificate, security notice, e-mail to users]
updated: 0.4.2
---

Besides the channels for the whole team (see Notifications) CON10ER sends **personal e-mails** – only to **confirmed addresses**.

## What you can choose {#auswahl}

Under **My account › E-mail notifications** you switch on or off:

- **Four-eyes requests** you may approve,
- the **outcome of your requests** (approved, rejected, executed, failed),
- **monitoring alarms** from “E-mail to users” channels that list you,
- **certificates expire** – if you may manage domains.

**Security notices** cannot be switched off: sign-in from an unknown device, second factor changed, API token created, password or address changed.

## Channel “E-mail to users” {#kanal}

Under **Notifications** an administrator creates a channel of kind **E-mail to users** and enters usernames. Rules and alarm rules use it like any other channel. Every listed person with a confirmed address who keeps alarms on receives it; people of other tenants are skipped.

## Setting up the system e-mail {#system-e-mail}

All these mails go through an **e-mail channel (SMTP)**. Choose it under **Notifications › System e-mail** (permission `settings:manage`) and send yourself a sample with **Test to me**. Without system e-mail, confirmation links, “Forgot password” and personal mails are off, and the interface says so.
