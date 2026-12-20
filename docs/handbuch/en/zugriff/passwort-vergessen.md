---
title: Forgot password
summary: Local accounts with a confirmed e-mail address reset their password themselves with a one-time link.
order: 16
related: [zugriff/mein-konto, zugriff/zwei-faktor, zugriff/e-mail-benachrichtigungen]
open_in: /settings/profile
open_in_label: Profile & e-mail
keywords: [forgot password, reset, link, e-mail, locked out, sign-in]
updated: 0.10.0
---

The sign-in page shows **Forgot password?** as soon as an administrator has set up email delivery under Settings › Server › E-mail delivery.

## How it works {#ablauf}

1. Enter your e-mail address (during the transition the old username works too).
2. If it belongs to a **local account with a confirmed address**, a link arrives. It is valid for **one hour** and works **once**; a new link invalidates older ones.
3. Use the link to set a new password. Afterwards **every session is ended**, and a **second factor** you set up is asked for at the next sign-in as usual.

You also get a security notice by e-mail. Every request and every reset is in the audit log.

## Protection against misuse {#schutz}

The answer is always the same – whether the account exists or not. Nobody can find out which addresses exist. Sign-in does the same: it always answers “E-mail address or password is wrong”. Requests are limited per address and per account (at most three links in a row). Only a fingerprint of the link is stored.

## When no link arrives {#kein-link}

Check your spam folder. Accounts from OIDC or LDAP reset their password at the provider. Without a confirmed address or without e-mail delivery, an administrator sets a new password under **Settings › Tenant › Users & roles › Users**.
