---
title: Backup policies
summary: A policy defines what is backed up from which host to which target, how long snapshots are kept and which hooks run before and after.
order: 30
runtimes: [docker]
related: [backups/ziele, backups/con10er-datenbank, stacks/volumes-und-bind-mounts, betrieb/zeitplaene]
open_in: /backups
open_in_label: Backups
keywords: [policy, sources, volumes, bind mounts, stacks, retention, hooks, pg_dump, schedule]
updated: 0.2.0
---

A **policy** connects a host with a target and says what is backed up.

## Create a policy {#anlegen}

1. Under **Backups** click **+ Create policy**.
2. Choose a name, **host** and **target**. The host can't be changed later.
3. Choose the **sources** (see below).
4. Set the **retention**.
5. Optional: hooks, additional tags and exclusions.
6. Under **Schedules** create a schedule of the type backup for the policy.

## Sources {#quellen}

- **Volumes:** single volumes of the host.
- **Stacks:** all named volumes of a stack plus its Compose file.
- **Bind mounts:** directories and files that containers of a stack mount from the host. You pick them one by one.
- **CON10ER database:** its own database, see [Back up the CON10ER database](hb:backups/con10er-datenbank). It is then the only source of the policy.

Volumes are mounted read-only. In the snapshot they live under `/data/<volume>`.

## Retention {#aufbewahrung}

You decide how many snapshots stay: the **last** n, **hourly**, **daily**, **weekly**, **monthly**, **yearly** or **all within** a duration such as `30d`. Older ones are removed after every backup. With “prune” restic frees the space right away too, which takes longer.

> [!TIP]
> A good start: 7 daily, 4 weekly and 6 monthly snapshots.

## Hooks {#hooks}

Hooks run before or after the backup, in the given order:

- **Run command** in a running container, for example `pg_dump` for a consistent database copy.
- **Stop container** and **Start container**.

If a before hook fails, nothing is backed up. After hooks always run, and stopped containers are always started again, even on errors.
