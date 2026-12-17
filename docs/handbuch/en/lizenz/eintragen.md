---
title: Entering, checking and grace period
summary: Enter and replace the key, offline license file, online check, 14 days of grace and what happens on expiry.
order: 20
related: [lizenz/editionen, betrieb/benachrichtigungen, assistent/freigaben]
keywords: [license key, licence key, cntr, activate, installation id, offline, license file, grace period, expiry, expired, invalid, check, move, remove, release, activ8]
open_in: /settings?tab=license
open_in_label: License
updated: 0.4.0
questions: What happens if the server is offline for a day? | How do I move the license to a new server? | What happens when my license expires?
---

You enter the license under **Settings › License** (permission `settings:manage`). Every change is in the audit log. [Open in CON10ER: License](app:/settings?tab=license)

## Entering the key {#eintragen}

1. Copy the key (`CNTR-XXXX-XXXX-XXXX-XXXX`) from the e-mail or the customer account.
2. Paste it under **Enter a new key** and click **Activate**.
3. CON10ER asks ACTIV.8, binds the license to the **installation ID** of this installation and shows edition, term and license values.

The key is stored encrypted and only shown masked. **Replace** enters a new key; the old one is released at ACTIV.8. **Remove** releases the installation and deletes key and token; Community applies afterwards.

The AI assistant can prepare this as well (tool `license_set`). You type the key yourself in a step of the plan; it never goes through the chat.

## Without internet {#offline}

For servers without internet access there is a **signed license file**:

1. Copy the **installation ID** under **Settings › License**.
2. Create an activation file (`.license`) with it in your customer account at ACTIV.8.
3. Click **upload a signed license file** and choose the file.

CON10ER verifies the signature with the public keys of ACTIV.8. It loads them on first contact and keeps them in the data directory; a server that never had internet needs access to `activ8.dev` once for that. Offline licenses are not checked online.

## Online check {#pruefung}

CON10ER checks the license at ACTIV.8 once a day, and before the last token it received expires. The answer is a signed token that CON10ER verifies itself; the license values come only from it. **Check online now** asks right away.

If ACTIV.8 cannot be reached nothing changes: CON10ER keeps working with the stored token and tries again every hour. A network error never locks anything.

## Expiry and grace period {#ablauf}

- **Grace period:** If the online check fails (server offline, ACTIV.8 unreachable) or the term ends, all functions stay usable for **14 days** after the last successful check. A banner shows until when.
- **After the grace period** CON10ER falls back to Community: Pro and Provider functions are locked, containers keep running, no data is lost. Hosts above the limit stay usable, only new ones cannot be added. OIDC and LDAP providers stay but cannot be changed; only administrators can still sign in through them.
- **Invalid:** If ACTIV.8 reports the license as invalid (blocked, refunded, all installations in use), Community applies at once. Look into your customer account.
- As soon as there is a valid license again, everything is as before.

## Notifications {#benachrichtigungen}

CON10ER reports through your [notification channels](hb:betrieb/benachrichtigungen) when the license expires in 14 and in 3 days (`license.expiring`), when the grace period starts (`license.grace`), when it is over (`license.expired`) and when ACTIV.8 reports the license as invalid (`license.invalid`).

## Moving to a new server {#umzug}

The license applies to the installation ID. For a new server, release it first: **Remove** on the old server, or release the installation in the customer account. Then enter the key on the new server. If you restore a database backup on a new server, the installation ID moves with it.
