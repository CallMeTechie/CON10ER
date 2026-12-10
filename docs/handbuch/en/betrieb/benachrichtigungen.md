---
title: Notifications
summary: Get notified about failed backups, disconnected agents or new vulnerabilities – via e-mail, ntfy, Gotify, Slack, Discord, Teams, Matrix or webhook.
order: 80
related: [backups/probleme, betrieb/zeitplaene, betrieb/haertung]
open_in: /notifications
open_in_label: Notifications
keywords: [notification, alert, e-mail, ntfy, gotify, slack, discord, teams, matrix, webhook, rule]
updated: 0.2.0
---

Notifications consist of **channels** (where to) and **rules** (when).

## Create a channel {#kanal}

1. Open **Notifications** and create a channel. [Open in CON10ER: Notifications](app:/notifications)
2. Choose the kind: webhook, ntfy, Gotify, Slack, Discord, Teams, Matrix or e-mail.
3. Enter the credentials. Secret fields are encrypted and never shown again.
4. Send a **test message**.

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
