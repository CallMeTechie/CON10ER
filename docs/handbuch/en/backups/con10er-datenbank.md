---
title: Back up the CON10ER database
summary: The built-in source “CON10ER database” backs up users, stacks, settings and audit log while running to any target, before every update too if you like.
order: 40
related: [backups/ziele, backups/wiederherstellen#datenbank, betrieb/sicherung, betrieb/update]
open_in: /backups
open_in_label: Backups
keywords: [con10er database, database, sqlite, postgresql, pg_dump, vacuum into, built in, before update, back up itself]
updated: 0.2.0
questions: How do I back up the CON10ER database to a storage box? | What about secret.key?
---

The database holds everything you set up in CON10ER: users, roles, stacks with revisions, settings and the audit log. The built-in source **CON10ER database** backs it up like any other source.

## Set up the database backup {#einrichten}

1. Create a target, ideally off-site, for example over SFTP. See [Set up an SFTP target](hb:backups/ziele#sftp).
2. Create a policy and choose **CON10ER database** as the source.
3. Tick **Also back up automatically before every CON10ER update**.
4. Create a schedule, for example daily.

The policy shows up in the list as **Built in**. You can switch the built-in policy to another target at any time.

## How it is backed up {#methode}

- **SQLite:** online backup with `VACUUM INTO`. The server keeps running.
- **PostgreSQL:** `pg_dump` in custom format in a short-lived helper container.

The copy goes straight into the restic container and is deleted afterwards. Snapshots carry tags such as `db:sqlite`, `schema:<version>` and the reason (`schedule`, `manual`, `update`).

## The master key {#schluessel}

`secret.key` is deliberately **not** backed up with it. Secrets, passwords and keys in the database are encrypted with it. Database and key together would reveal everything in plain text.

> [!WARNING]
> Keep `secret.key` (or the value of `CON10ER_SECRET_KEY`) separately, for example in a password manager. Without it all encrypted values are unreadable after a restore.

How to restore is described under [Restore the database](hb:backups/wiederherstellen#datenbank).
