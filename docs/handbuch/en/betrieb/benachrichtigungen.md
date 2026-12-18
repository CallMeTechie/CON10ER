---
title: Notifications
summary: Get notified about failed backups, disconnected agents or new vulnerabilities – via e-mail, ntfy, Gotify, Slack, Discord, Teams, Matrix or webhook.
order: 80
related: [backups/probleme, betrieb/zeitplaene, betrieb/haertung]
open_in: /settings/tenant/notifications
open_in_label: Notifications
keywords: [notification, alert, e-mail, ntfy, gotify, slack, discord, teams, matrix, webhook, rule]
updated: 0.4.3
---

Notifications consist of **channels** (where to) and **rules** (when).

## Create a channel {#kanal}

1. Open **Settings › Tenant › Notifications** and create a channel. [Open in CON10ER: Notifications](app:/settings/tenant/notifications)
2. Choose the kind: webhook, ntfy, Gotify, Slack, Discord, Teams, Matrix or e-mail.
3. Enter the credentials. Secret fields are encrypted and never shown again.
4. Send a **test message**.

For **e-mail** it is enough to switch on **Use the server's email delivery** and enter the recipients: SMTP server and sender then come from **Settings › Server › E-mail delivery** (see [Setting up email delivery](hb:zugriff/e-mail-benachrichtigungen#system-e-mail)). Without it you enter the channel's own SMTP server.

## Rules {#regeln}

A rule connects events with a channel, optionally only for certain hosts and from a minimum severity. Important events:

- `backup.failed`, `backup.succeeded`
- `job.failed`, `stack.deploy.failed`, `git.sync.failed`
- `agent.disconnected`, `agent.connected`
- `scan.completed`, `image.update_available`
- `auth.lockout` (account locked after failed attempts)

> [!TIP]
> Subscribe to at least `backup.failed`, `agent.disconnected` and `auth.lockout`.

You allow targets in private networks with `CON10ER_NOTIFY_ALLOW_PRIVATE` or `CON10ER_NOTIFY_ALLOW_HOSTS`.
