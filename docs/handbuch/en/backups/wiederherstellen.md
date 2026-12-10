---
title: Restore
summary: Browse snapshots and bring data back into a new volume or the original one – and restore the CON10ER database step by step.
order: 50
runtimes: [docker]
related: [backups/grundlagen, backups/con10er-datenbank, betrieb/sicherung]
open_in: /backups?tab=snapshots
open_in_label: Backups › Snapshots
keywords: [restore, recover, snapshot, bring back, volume, in place, restore database]
updated: 0.2.0
questions: How do I get a single file back from a backup? | How do I restore the database?
---

Under **Backups › Snapshots** you see all states of a target. You can browse every snapshot and restore it fully or partly.

## Restore a volume {#volume}

1. Choose the snapshot and click **Restore**.
2. Choose the **Directory in the snapshot**, for example `/data/db-data`.
3. Choose **Into a new volume** as the target (safe, existing data stays untouched) or **Back into the volume** (overwrites).
4. Optional: limit it to single paths and stop the containers using the volume meanwhile.
5. Click **Restore**.

> [!TIP]
> Restore into a new volume first and check the content in the file browser. Only when everything is right, swap the volume in the stack.

> [!WARNING]
> When writing back into the original volume, files are replaced by the snapshot's state. Newer changes to these files are lost.

## Restore the database {#datenbank}

CON10ER never replaces its own running database itself. For snapshots of the CON10ER database the interface shows instructions with commands for your installation instead (container, binary or systemd):

1. Stop the server.
2. Bring the snapshot back into the data directory (SQLite) or load the dump with `pg_restore` (PostgreSQL).
3. Start the server. Migrations run automatically.
4. Sign in and verify the integrity of the hash chain in the audit log.

The target's password isn't part of the commands. Set it as `RESTIC_PASSWORD` beforehand. For SFTP targets the commands mount `~/.ssh`.
