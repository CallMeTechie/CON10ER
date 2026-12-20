---
title: E-mail notifications
summary: Personal e-mails about requests, alarms and certificates, mandatory security notices and the email delivery CON10ER sends them with.
order: 17
related: [zugriff/mein-konto, betrieb/benachrichtigungen, zugriff/vier-augen]
open_in: /settings/profile
open_in_label: Profile & e-mail
keywords: [notification, e-mail, email delivery, system e-mail, smtp, alarm, four eyes, certificate, security notice, e-mail to users]
updated: 0.4.3
---

Besides the channels for the whole team (see Notifications) CON10ER sends **personal e-mails** – only to **confirmed addresses**.

## What you can choose {#auswahl}

Under **Settings › Personal › My notifications** you switch on or off:

- **Four-eyes requests** you may approve,
- the **outcome of your requests** (approved, rejected, executed, failed),
- **monitoring alarms** from “E-mail to users” channels that list you,
- **certificates expire** – if you may manage domains.

**Security notices** cannot be switched off: sign-in from an unknown device, second factor changed, API token created, password or address changed.

## Channel “E-mail to users” {#kanal}

Under **Settings › Tenant › Notifications** an administrator creates a channel of kind **E-mail to users** and enters e-mail addresses (former usernames still work). Rules and alarm rules use it like any other channel. Every listed person with a confirmed address who keeps alarms on receives it; people of other tenants are skipped.

## Setting up email delivery {#system-e-mail}

The server sends all these mails through **one SMTP account** that applies to the whole installation. Set it up under **Settings › Server › E-mail delivery** (permission `settings:manage`): SMTP server, encryption (TLS on port 465, STARTTLS on port 587 or none – only to an SMTP server on the same machine), optional port, user name and password, the sender (e.g. `CON10ER <hello@example.com>`) and optionally a reply-to address. The password is stored encrypted and never shown again. [Open in CON10ER: Email delivery](app:/settings/server/mail)

**Test to me** sends a sample to the address in **Settings › Personal › Profile & e-mail**; if delivery fails, CON10ER shows the SMTP server's answer. **Turn delivery off** deletes the account. Without email delivery, confirmation links, “Forgot password” and personal mails are off, and the interface says so.

E-mail channels under **Settings › Tenant › Notifications** can use the same account: with **Use the server's email delivery** you only enter the recipients there. Only server administrators may switch this on; administrators of a tenant enter their own SMTP server.

> [!NOTE]
> Up to 0.4.2 an administrator chose an e-mail channel under Notifications for this. On update CON10ER copies SMTP server, sender and password of that channel into the email delivery automatically; the channel itself stays as it is.
