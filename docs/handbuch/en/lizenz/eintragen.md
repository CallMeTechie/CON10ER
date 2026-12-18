---
title: Entering, checking and grace period
summary: Enter and replace the key, offline license file, online check, 14 days of grace and what happens on expiry.
order: 20
related: [lizenz/editionen, betrieb/benachrichtigungen, assistent/freigaben]
keywords: [license key, licence key, cntr, activate, installation id, offline, license file, grace period, expiry, expired, invalid, check, move, remove, release, activ8, jwks, public keys, eol, end of life, end of support]
open_in: /settings/server/license
open_in_label: License
updated: 0.4.0
questions: What happens if the server is offline for a day? | How do I move the license to a new server? | What happens when my license expires? | What does the end of support mean for my lifetime license?
---

You enter the license under **Settings › Server › License** (permission `settings:manage`). Every change is in the audit log. [Open in CON10ER: License](app:/settings/server/license)

## Entering the key {#eintragen}

1. Copy the key (`CNTR-XXXX-XXXX-XXXX-XXXX`) from the e-mail or the customer account.
2. Paste it under **Enter a new key** and click **Activate**.
3. CON10ER asks ACTIV.8, binds the license to the **installation ID** of this installation and shows edition, term and license values.

The key is stored encrypted and only shown masked (card **Current plan**). If you enter another key, the old one is released at ACTIV.8. **Remove license** releases the installation and deletes key and token; Community applies afterwards.

The AI assistant can prepare this as well (tool `license_set`). You type the key yourself in a step of the plan; it never goes through the chat.

## Without internet {#offline}

If the server cannot reach ACTIV.8, you load the license as a file under **Settings › Server › License › Server without internet**. You download the files in the customer area under Licenses.

1. Copy the **installation ID**.
2. **Public ACTIV.8 keys:** A server that never reached ACTIV.8 needs them to check signatures. Download the key file (JWKS, JSON) from the customer area and click **Upload file** next to it. CON10ER only accepts Ed25519 signing keys for EdDSA; if the file holds any other key, it is rejected as a whole. The keys are added to the stored ones. You only need a new file when ACTIV.8 changes its keys.
3. **Offline license file:** Create a license file (`.license`) with the installation ID in the customer area and upload it. It is signed and bound to this installation ID; load the new file after every renewal or plan change.

Offline licenses are not checked online. Every upload is in the audit log (`license.import`, `license.keys_import`, `license.eol_import`).

## Online check {#pruefung}

CON10ER checks the license at ACTIV.8 once a day, and before the last token it received expires. The answer is a signed token that CON10ER verifies itself; the license values come only from it. **Check online now** asks right away.

If ACTIV.8 cannot be reached nothing changes: CON10ER keeps working with the stored token and tries again every hour. A network error never locks anything.

## Expiry and grace period {#ablauf}

- **Grace period:** If the online check fails (server offline, ACTIV.8 unreachable) or the term ends, all functions stay usable for **14 days** after the last successful check. A banner shows until when.
- **After the grace period** CON10ER falls back to Community: Pro and Provider functions are locked, containers keep running, no data is lost. Hosts above the limit stay usable, only new ones cannot be added. OIDC and LDAP providers stay but cannot be changed; only administrators can still sign in through them.
- **Invalid:** If ACTIV.8 reports the license as invalid (blocked, refunded, all installations in use), Community applies at once. Look into your customer account.
- As soon as there is a valid license again, everything is as before.

## End of support (EOL) {#eol}

When the vendor ends the support of CON10ER, ACTIV.8 publishes a signed **EOL file**. Until then there is none; that is the normal case.

- **With internet** CON10ER asks once a day, together with the license check. As long as nothing is announced, nothing changes.
- **Without internet** you upload the file from the customer area under **Server without internet › EOL file**.

CON10ER only accepts the file if its signature matches the public keys of ACTIV.8 and it was issued for CON10ER. Then the notice **End of support announced** with the vendor's text appears at the top of the license page and, for administrators, on every page. **Lifetime licenses then keep running without ACTIV.8:** they need no online check and no longer lapse because a check is missing. Subscriptions are not affected; they end as agreed.

## Notifications {#benachrichtigungen}

CON10ER reports through your [notification channels](hb:betrieb/benachrichtigungen) when the license expires in 14 and in 3 days (`license.expiring`), when the grace period starts (`license.grace`), when it is over (`license.expired`) and when ACTIV.8 reports the license as invalid (`license.invalid`).

## Moving to a new server {#umzug}

The license applies to the installation ID. For a new server, release it first: **Remove** on the old server, or release the installation in the customer account. Then enter the key on the new server. If you restore a database backup on a new server, the installation ID moves with it.
