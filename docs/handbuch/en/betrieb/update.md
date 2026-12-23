---
title: Update
summary: Update CON10ER safely – from the interface with a verified signature and rollback, or by hand; with a backup first and agents on the same version.
order: 50
related: [backups/con10er-datenbank, betrieb/sicherung, hosts/agent]
keywords: [update, upgrade, self-update, signature, cosign, new version, migration, downgrade, update agent, backup before update, rollback]
open_in: /settings/server/updates
open_in_label: Updates
updated: 0.11.0
questions: How do I update CON10ER? | Can I go back to the old version?
---

New versions bring features and security fixes. An update usually takes a minute.

## Backup before an update {#backup-vor-update}

Before every server update CON10ER can automatically create a backup of its own database. Create a target first, for example over SFTP, and a policy with the source **CON10ER database** and the option **Also back up automatically before every CON10ER update**, see [Back up the CON10ER database](hb:backups/con10er-datenbank).

> [!WARNING]
> There is no downgrade. You can only go back with the backup from **before** the update.

## From the interface {#oberflaeche}

Under **Settings › Server › Updates** (permission `system:update`) CON10ER shows the installed and the newest version with what's new from the changelog. [Open in CON10ER: Updates](app:/settings/server/updates)

- **Check now** asks GitHub right away; otherwise CON10ER checks daily. You set the **Channel** (stable or pre-releases) and **Notify about new versions** below.
- Before every installation CON10ER verifies the release's **signature** (cosign). Without a valid signature **Update now** stays locked.
- **Update now** optionally backs up the database first, loads the new version and restarts. In a container a short-lived helper container replaces the server with the same configuration; if the new version doesn't start cleanly, it **rolls back**. As a binary or systemd service the file is replaced atomically.
- The page reloads itself after the restart; every run is in the history and the audit log.

The AI assistant can propose an update too. It's a high-risk plan and only runs once people approve it.

## Update with Docker Compose {#compose}

Without the Docker socket in the server container, or if you prefer to update yourself:

1. Read in the changelog what changes.
2. Back up the database and the data volume.
3. Set the new version and restart:

```bash Terminal
cd /opt/con10er
sed -i 's/^CON10ER_VERSION=.*/CON10ER_VERSION=0.2.0/' .env
docker compose pull
docker compose up -d
```

The database is migrated automatically on start. In the log you see `applied migration` and `database ready`. So that a later `docker compose up` doesn't start the old version after an update from the interface, adjust `CON10ER_VERSION` then too.

If you installed with the [installation script](hb:erste-schritte/installation#skript), running it again does step 3: `curl -fsSL https://con10er.com/install.sh | sh` shows the installed and the new version and updates after you confirm (`--yes` without asking, `--version vX.Y.Z` for a specific version). It checks the checksum of the new `compose.yaml`, keeps the old one as `compose.yaml.bak` and sets `CON10ER_VERSION` correctly even after an update from the interface. If you changed `compose.yaml` by hand, it stays as it is and the new version is placed next to it as `compose.yaml.new`. An update does not change Docker networks; if CON10ER could use a network with IPv6, the script names the command for it (`--ipv6`, see [IPv6](hb:domains/edge#ipv6)).

## Update the agents {#agenten}

Server and agents should run the same version. Under **Settings › Server › Updates** you update single agents or, with **Update all agents**, all of them to the server's version; the signature is verified here too. Offline agents follow as soon as they connect. Older agents (before 0.2.0) and agents without a container you restart on the host by hand with the new image. Volume and settings stay, no new token is needed.

## When something goes wrong {#probleme}

- `database schema is newer than this release supports`: an older version runs than last time. Start the new version or restore the backup.
- `secret key: …`: `secret.key` is missing or `CON10ER_SECRET_KEY` is wrong. Restore the original key.
