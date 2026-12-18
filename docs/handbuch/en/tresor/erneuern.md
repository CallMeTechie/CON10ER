---
title: Renewing values and expiry
summary: Replace a value in the vault and restart the affected stacks right away. CON10ER reminds you before an entry expires.
order: 20
related: [tresor/ueberblick, stacks/secrets-und-variablen#tresor, betrieb/benachrichtigungen]
open_in: /settings/tenant/tresor
open_in_label: Vault
keywords: [renew, rotate, rotation, new value, restart, expiry, expired, reminder, vault.expiring, unused]
updated: 0.5.0
---

## Renew a value {#erneuern}

1. Open the entry and click **Renew value**.
2. Enter the new value and optionally a new expiry date. For known formats (Stripe, GitHub, GitLab …) CON10ER confirms that the value fits.
3. **These stacks use the value** lists every stack whose secrets refer to the entry, with host, affected services and state.
4. **Save only** replaces the value. **Save and restart now** also recreates the containers of the chosen stacks – only the services that use the value.

Until the restart the containers keep working with the old value. Only delete the old value at the provider once everything runs.

Git sources use the new value on their next fetch, image pulls right away – no restart needed.

## New value in a stack {#neustart}

If an entry got a new value after the last deploy, the **Secrets** tab of the stack shows a notice “… has a new value” with the affected services. **Restart now** recreates these services (like the action “Recreate”), **Later** hides the notice. You need `stack:deploy`; if four eyes apply to deploys on the host, this becomes an approval request.

## Expiry and reminder {#ablauf}

For tokens with an expiry date, enter **Expires on** and choose **Remind** (3, 7, 14 or 30 days before). The vault then shows:

- **expires in N days** once the date is closer than the reminder (at least 30 days),
- **expired** after the date,
- **unused for N days** for entries without expiry that nobody used for 60 days and that are used nowhere.

At the reminder time CON10ER sends the event `vault.expiring` once: to the notification channels whose rules subscribe to it, and by e-mail to everyone with `vault:manage` who switched on reminders of expiring certificates in their profile. A new expiry date re-arms the reminder. Expired entries are still used by stacks and Git sources (the log notes it); the assistant and MCP may no longer use them.
