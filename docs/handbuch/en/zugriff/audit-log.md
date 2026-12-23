---
title: Audit log
summary: Every action is in the audit log with person, time and result. A hash chain shows whether someone changed entries.
order: 50
related: [zugriff/benutzer-und-rollen, container/logs-und-terminal, assistent/ueberblick]
open_in: /settings/tenant/audit
open_in_label: Tenant audit log
keywords: [hidden, reveal, asterisks, privacy, personal data, delete, audit, audit log, log, traceability, hash chain, integrity, who did, recording]
updated: 0.2.0
---

The **audit log** answers the question: who did what and when? Every change, every sign-in and every access by the AI assistant is in it.

## Read entries {#lesen}

Every entry shows time, actor, action (such as `stack.deploy`), target and result. You filter by action and actor. **Only entries of this account** in the details of an entry shows everything the same account did. You recognise the assistant's actions by the actor `assistant:<account>`, automatic actions by `system`.

## Reveal hidden details {#aufdecken}

Details about people are partly hidden: names as `ma***`, e-mail addresses as `m***@e***.com`, IP addresses as `203.0.***.***`. Of the browser you only see name and system. Names of system and service accounts stay readable.

With the permission `audit:reveal` there is an **eye** next to every entry. It shows the details of this entry in full; **Reveal all shown** does so for the whole list. When you leave the page, they are hidden again.

> [!NOTE]
> Every reveal is itself in the audit log: who it was and which entries were concerned. If the operator reveals entries of a tenant, the tenant sees that in its log.

Of the built-in roles only Administrator has `audit:reveal`. Without it, the **Actor** filter only finds system and service accounts and your own name. The AI assistant, remote support and a borrowed view never reveal anything.

**Export as CSV** delivers the details hidden. With `audit:reveal` you can also choose all names and addresses for the export.

## Delete personal data {#loeschen}

**Audit log › Personal data** lists deleted users whose names are still in the log. **Delete** removes the name, e-mail and IP addresses of this person for good. You need `audit:reveal` and `user:manage`.

The entries themselves stay: time, action, result and the internal account ID. Instead of the name they show **deleted**.

- **After a time:** in the server audit log the operator can have personal data deleted automatically after a number of days, for all tenants. This is off at first.
- **CON10ER Cloud:** when a customer is deleted for good, their personal data also disappears from the operator's audit log.

> [!WARNING]
> Older backups still contain the deleted details until you delete those backups. This applies to full backups with audit log and to backups of the CON10ER database.

## Verify integrity {#integritaet}

The entries form a hash chain: every entry contains a fingerprint of the previous one. **Verify integrity** tells you whether someone changed the database afterwards.

Of personal data the chain only contains a fingerprint. The check therefore notices when someone changes a name, and still succeeds when you delete it. It tells you how many entries are affected.

After the update to this version, CON10ER converts older entries once in the background. If the log was already damaged before, the check keeps reporting that.

## Terminal recordings {#aufzeichnungen}

Container and host terminals are recorded. In the audit log you play them back like a video.

Whoever has `audit:read` may read it, for example the Administrator and Auditor roles. The list of recordings shows user names in full.
