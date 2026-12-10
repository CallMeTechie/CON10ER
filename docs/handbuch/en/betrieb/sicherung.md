---
title: Back up CON10ER itself
summary: What you must back up to restore CON10ER after a failure – database, master key and internal CA.
order: 60
related: [backups/con10er-datenbank, backups/wiederherstellen#datenbank, betrieb/update]
keywords: [backup, secret.key, master key, ca, data volume, disaster recovery, restore]
updated: 0.2.0
---

If your server fails, you need three things to restore CON10ER.

## What must be backed up {#was}

| Part | Where | Without a backup |
|---|---|---|
| Database | `/data/con10er.db` or your PostgreSQL database | users, stacks, revisions, audit log and settings are gone |
| Master key | `/data/secret.key` or `CON10ER_SECRET_KEY` | secrets, passwords and keys in the database are unreadable |
| Internal CA | `/data/pki/` | all agents must be enrolled again |

## The simple way {#einfach}

Back up the database with the built-in source [CON10ER database](hb:backups/con10er-datenbank) and keep `secret.key` separately in your password manager. Back up the CA once as well, or enroll the agents again after a total loss.

## Cold backup {#kalt}

Without a backup target it also works by hand: stop the server briefly, archive the data volume, start again.

```bash Terminal
docker stop con10er
docker run --rm -v con10er_data:/data:ro -v "$PWD":/backup busybox:1.37 \
  tar czf /backup/con10er-$(date +%Y%m%d).tar.gz -C /data .
docker start con10er
```

> [!WARNING]
> Database and master key together reveal all secrets in plain text. Don't keep them in the same place.
