---
title: Benachrichtigungen
summary: Lass dich bei fehlgeschlagenen Backups, getrennten Agenten oder neuen Lücken benachrichtigen – per E-Mail, ntfy, Gotify, Slack, Discord, Teams, Matrix oder Webhook.
order: 80
related: [backups/probleme, betrieb/zeitplaene, betrieb/haertung]
open_in: /settings/tenant/notifications
open_in_label: Benachrichtigungen
keywords: [benachrichtigung, alarm, e-mail, ntfy, gotify, slack, discord, teams, matrix, webhook, regel]
updated: 0.4.3
---

Benachrichtigungen bestehen aus **Kanälen** (wohin) und **Regeln** (wann).

## Kanal anlegen {#kanal}

1. Öffne **Einstellungen › Mandant › Benachrichtigungen** und lege einen Kanal an. [In CON10ER öffnen: Benachrichtigungen](app:/settings/tenant/notifications)
2. Wähle die Art: Webhook, ntfy, Gotify, Slack, Discord, Teams, Matrix oder E-Mail.
3. Trag die Zugangsdaten ein. Geheime Felder werden verschlüsselt und nie wieder angezeigt.
4. Schick eine **Testnachricht**.

Bei **E-Mail** reicht es, **Server-E-Mail-Versand verwenden** einzuschalten und die Empfänger einzutragen: SMTP-Server und Absender kommen dann aus **Einstellungen › Server › E-Mail-Versand** (siehe [E-Mail-Versand einrichten](hb:zugriff/e-mail-benachrichtigungen#system-e-mail)). Ohne den Haken trägst du einen eigenen SMTP-Server für den Kanal ein.

## Regeln {#regeln}

Eine Regel verbindet Ereignisse mit einem Kanal, optional nur für bestimmte Hosts und ab einer Mindestschwere. Wichtige Ereignisse:

- `backup.failed`, `backup.succeeded`
- `job.failed`, `stack.deploy.failed`, `git.sync.failed`
- `agent.disconnected`, `agent.connected`
- `scan.completed`, `image.update_available`
- `auth.lockout` (Konto nach Fehlversuchen gesperrt)

> [!TIPP]
> Mindestens `backup.failed`, `agent.disconnected` und `auth.lockout` solltest du abonnieren.

Ziele in privaten Netzen erlaubst du mit `CON10ER_NOTIFY_ALLOW_PRIVATE` oder `CON10ER_NOTIFY_ALLOW_HOSTS`.
