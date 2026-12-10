---
title: How backups work in CON10ER
summary: CON10ER backs up volumes, bind mounts, stacks and its own database with restic – encrypted, deduplicated and directly from the host to the target.
order: 10
runtimes: [docker]
related: [backups/ziele, backups/richtlinien, backups/wiederherstellen, backups/con10er-datenbank]
open_in: /backups
open_in_label: Backups
keywords: [backup, back up, restic, snapshot, encrypted, target, repository, policy, 3-2-1]
updated: 0.2.0
questions: What is the easiest way to back up my data? | Where should I store my backups?
---

Backups in CON10ER have two parts: a **target** where data goes and a **policy** that says what is backed up when. Every backup results in a **snapshot**.

![A policy backs up volumes, bind mounts or the database of a host with restic directly to the target.](backup-en.svg)

## restic does the work {#restic}

For every backup CON10ER starts a short-lived container with **restic** on the host. It mounts the data read-only and writes it directly to the target. So the data doesn't pass through the CON10ER server.

- **Encrypted:** without the restic password nobody can read the backups, not even the provider of the target.
- **Deduplicated:** unchanged data is stored only once. Daily backups need little space that way.
- **Snapshots:** every state can be browsed and restored on its own.

## Your first backup in three steps {#start}

1. Create a **target**, for example an SFTP storage box or an S3 bucket. See [Backup targets](hb:backups/ziele).
2. Create a **policy**: host, target, sources and retention. See [Policies](hb:backups/richtlinien).
3. Under **Schedules** create a schedule of the type backup, for example daily at 02:30. Or click **Back up now**.

[Open in CON10ER: Backups](app:/backups)

> [!TIP]
> Remember the 3-2-1 rule: three copies, two different media, one of them off-site. A directory on the same server doesn't protect you against a disk failure.

## The Backups page {#seite}

At the top you find key figures: number of policies, results of the last 24 hours and the usage of the targets. Below are the tabs **Policies**, **Repositories** (the targets) and **Snapshots**.

## Permissions {#rechte}

`backup:read` shows everything, `backup:run` starts backups, `backup:manage` manages policies (and, globally, targets), `backup:restore` restores. The AI assistant may read and start backups.
