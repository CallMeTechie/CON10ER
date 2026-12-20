---
title: First sign-in
summary: Create the first administrator account with the setup token, set up a second factor and get to know the interface.
order: 30
related: [erste-schritte/installation, zugriff/zwei-faktor, zugriff/benutzer-und-rollen]
open_in: /settings/security
open_in_label: Security
keywords: [sign in, login, setup, administrator, first account, password]
updated: 0.10.0
---

On the first visit CON10ER shows the **Initial setup**. Here you create the first account. It gets the administrator role and may do everything.

## Create the first account {#konto}

1. Copy the setup token from the log (`docker logs con10er 2>&1 | grep setup_token`).
2. Paste it on the **Initial setup** page.
3. Enter your **e-mail address** (it is your login name), a display name and a long password.
4. Click **Create account**. You are signed in afterwards.

The token only works as long as no account exists. Until then it is created anew on every start and written to the log. Only make CON10ER reachable from outside afterwards.

## Set up a second factor {#zweiter-faktor}

As an administrator you protect root access. So set up a second factor right away: an authenticator app (TOTP) or a passkey. [Open in CON10ER: Security](app:/settings/security)

> [!TIP]
> Keep the ten recovery codes in a safe place, for example your password manager. They get you in when your phone is gone.

## The interface {#oberflaeche}

- The **dashboard** shows hosts, running containers, warnings and the latest activity.
- At the top left you pick the **environment**: all hosts or a specific one.
- The **inbox** at the top right shows open approvals waiting for you and notices, such as expiring vault entries or an available update.
- The sidebar shows only daily work: the pages of the environment at the top, below them backups, vulnerabilities, monitoring and schedules & jobs. At the very bottom are **Settings** and **Help & support** (key `?`).
- **Settings** is ordered by level: **Personal** (green, only your account), **Tenant** (indigo, everyone in the tenant, such as users & roles, notifications, vault, audit log) and **Server** (orange, operators only).
- The menu with your name at the bottom of the sidebar opens your **personal settings**, switches the language and signs you out. Operators carry the orange **Operator** badge there.

Continue with [your first stack](hb:erste-schritte/erster-stack).
