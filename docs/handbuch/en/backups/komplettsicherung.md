---
title: Full backup & moving servers
summary: Back up a whole tenant or the whole server into one encrypted file, apply it again with a preview and move to a new server.
order: 55
runtimes: [docker]
related: [backups/grundlagen, backups/ziele, backups/wiederherstellen, lizenz/eintragen]
open_in: /backups?tab=complete
open_in_label: Backups › Full backup
keywords: [full backup, move, migrate server, c10backup, export, import, recovery code, passphrase, backup key, partial backup, server backup, undo]
updated: 0.7.0
questions: How do I move CON10ER to a new server? | What do I do if I forgot the passphrase? | What is in a full backup?
---

A **full backup** is a single file ending in `.c10backup`. It holds everything that makes up a tenant: stacks with their settings, domains and routes, vault, users, roles and groups, notifications, schedules, backup policies and targets, apps, maintenance windows and approvals. The **server backup** also holds all tenants and the server settings. With either file you bring back a state or move to a new server.

You find it under **Backups › Full backup**. The server backup lives under [Settings › Server › Server backup](app:/settings/server/backup) and is for operators only.

## What is in the file {#inhalt}

| Part | In the file | Note |
| --- | --- | --- |
| Stacks, compose, environments, Git link | yes | |
| Volume data | your choice | "Leave in the target" (only references to your policies' snapshots) or "Include data" |
| Domains, routes, DNS zones | yes | |
| Vault | yes | values stay encrypted and are never shown |
| Users, roles, groups | yes | with password hash, 2FA and passkeys; your own account is never overwritten on import |
| Notifications, schedules, policies, targets | yes | |
| Audit log | your choice | |
| Licence | no | activate it again on the new server, see [Moving](#umzug) |
| Certificates | no | the new server issues them again as soon as the domains point to it |
| API tokens and service accounts | no | create them again |

The head of the file is readable and contains no names: kind, version, date, key fingerprint and checksums. Everything else is encrypted (AES-256-GCM, every part with its own key) and signed. CON10ER detects a changed or truncated file when opening it.

## Backup key and recovery code {#schluessel}

So that CON10ER can back up at night without knowing your passphrase, you set up a **backup key** once:

1. Open **Backups › Full backup** and click **Set up key**.
2. Choose a passphrase (at least four words or 16 characters).
3. CON10ER shows a **recovery code** like `KRNT-6SEX-…` once. Print it or write it down and confirm.

The server encrypts with the public part of the key. Only your passphrase or the recovery code opens the secret part. The **fingerprint** (`c10k1-…`) is in every file; compare it with your printout when importing.

> [!ACHTUNG]
> Without passphrase and recovery code no file can be opened any more – not even by the vendor. Keep both outside the server.

**Forgot the passphrase?** Open the file with the recovery code and then set a new one under **Change passphrase**. **Lost the code?** Create a new one with **Print again**; the old one stops working. For a single file you can also choose an **own passphrase** just for that file instead of the key.

## Backing up {#sichern}

1. Click **Back up now**.
2. Choose **Leave data in the target** (a few MB, volumes come from your policies' snapshots) or **Include data** (everything in the file).
3. Choose the encryption: backup key or own passphrase.
4. Choose where to: a backup target, download or both.
5. Click **Create backup**. CON10ER checks the finished file right away (checksums and signature).

With **Partial backup** you pick single stacks. What they need to run – vault entries, domains, schedules, policies, alerts – CON10ER takes along automatically.

## Automatic backups {#zeitplan}

Under **Full backup › Schedule** you set how often (daily or weekly), at what time and how many files CON10ER keeps (latest files plus one per month). During a maintenance window the backup waits until it ends.

- **Every Sunday** CON10ER checks the newest file in the target without the key: download, checksums, signature, all parts complete.
- The **test restore** with passphrase decrypts a file and computes a dry run against today's state without changing anything.

If a backup or check fails, the tenant's admins get a message in the inbox and through their notifications.

## Applying with a preview {#import}

1. Click **Import** and choose the file (up to 5 GB upload directly, open larger files from a backup target). Three files per tenant stay open; another one closes the oldest. Uploaded files with more than 128 MiB of configuration (data does not count) are imported by the operator only.
2. **Unlock:** enter the passphrase or recovery code.
3. **Preview:** CON10ER compares the file with today's state and shows *new*, *replace*, *unchanged* or *conflict* for every entry. Choose the mode:
   - **Only missing** creates what is missing and leaves existing things alone.
   - **Replace** restores the state of the file.
   - **Create as copy** creates everything under a new name, for example `nextcloud-kopie`.
4. **Decide conflicts**, for example a domain that another stack uses here by now. While a conflict is open, nothing can be applied.
5. Check the **mappings**: hosts and backup targets of the file to those of this server.
6. Click **Apply**. Before that CON10ER creates a **checkpoint**.

Entries that only exist here stay. To remove them, tick that explicitly. The report shows what was created, replaced and resolved, who gets notified and which DNS records still point to the old server. **Report (PDF)** prints it.

> [!TIPP]
> **Undo** applies the checkpoint again with one click for 7 days. Whatever changed since is lost.

The import refuses a file from a **newer CON10ER version**: "Please update CON10ER first". Update the server first in that case.

## Moving to a new server {#umzug}

1. **Old server:** under **Settings › Server › Server backup** click **Back up now** and download the file (or put it in a target the new server can reach). Have the passphrase or recovery code at hand.
2. **Release the licence:** the licence is not in the backup. Release it on the old server, see [Moving the licence](hb:lizenz/eintragen#umzug).
3. **New server:** install CON10ER and open it in the browser. On the first-setup page choose **Restore from backup**.
4. Enter the **setup token** from the server log, choose the file and unlock it with the passphrase or recovery code.
5. Check what changes (new IP address, certificates, licence, hosts), then **Start restore**. All tenants, users and settings come back; you sign in with your existing account.
6. **Change DNS:** the report lists every domain with the address it points to right now. Point the A and AAAA records to the new server. As soon as a domain points to it, CON10ER issues its certificate again.
7. Enter the **licence** again under [Settings › Server › Licence](app:/settings/server/license).
8. **Other hosts:** for every agent the report shows a ready command that connects it to the new server.

> [!TIPP]
> Keep the old server running until everything is green on the new one. Only then change the DNS records – that way there is no downtime.

## Permissions and log {#rechte}

Backing up needs the permission `backup:full-export`, applying needs `backup:full-import`. To include the audit log you also need `audit:reveal`, because the file contains all names and addresses from it. Tenant admins back up and import only their own tenant; the server backup is reserved for the operator. Every backup, download, import and undo is in the audit log.

**An import never does more than you may do yourself.** `backup:full-import` opens the import. For every item CON10ER also checks the permission you would need to create it by hand, for example `vault:manage` for the vault or `user:manage` for users, and checks the values as the interface does. Users, roles and groups with more permissions than you hold are not imported. The report lists what was left out and why.

- Everything ends up in the tenant you import into. Backup targets, vault entries and hosts of other tenants cannot be assigned.
- If you may not deploy, or deployments need a four-eyes approval here, only the **draft** of a stack comes back. If restores need an approval, bring data back one by one under **Backups**.
- Audit log entries from the file carry the note **Imported from a backup**. CON10ER cannot vouch for them.

Restoring a whole server as the operator still takes over everything.
