---
title: Update
summary: Update CON10ER safely – with a backup first, automatic migrations and agents on the same version.
order: 50
related: [backups/con10er-datenbank, betrieb/sicherung, hosts/agent]
keywords: [update, upgrade, new version, migration, downgrade, update agent, backup before update]
updated: 0.2.0
questions: How do I update CON10ER? | Can I go back to the old version?
---

New versions bring features and security fixes. An update usually takes a minute.

## Backup before an update {#backup-vor-update}

Before every server update CON10ER can automatically create a backup of its own database. Create a target first, for example over SFTP, and a policy with the source **CON10ER database** and the option **Also back up automatically before every CON10ER update**, see [Back up the CON10ER database](hb:backups/con10er-datenbank).

> [!WARNING]
> There is no downgrade. You can only go back with the backup from **before** the update.

## Update with Docker Compose {#compose}

1. Read in the changelog what changes.
2. Back up the database and the data volume.
3. Set the new version and restart:

```bash Terminal
cd /opt/con10er
sed -i 's/^CON10ER_VERSION=.*/CON10ER_VERSION=0.2.0/' .env
docker compose pull
docker compose up -d
```

The database is migrated automatically on start. In the log you see `applied migration` and `database ready`.

## Update the agents {#agenten}

Server and agents should run the same version. On every host restart the agent with the new image. Volume and settings stay, no new token is needed.

## When something goes wrong {#probleme}

- `database schema is newer than this release supports`: an older version runs than last time. Start the new version or restore the backup.
- `secret key: …`: `secret.key` is missing or `CON10ER_SECRET_KEY` is wrong. Restore the original key.
