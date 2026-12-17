---
title: The app catalog
summary: Ready-made stacks from templates – Nextcloud, Gitea, Vaultwarden, Paperless-ngx and more. What the official catalog contains, what “signed” means and where the images come from.
order: 10
runtimes: [docker]
related: [app-vorlagen/installieren, app-vorlagen/eigene-kataloge, vorlagen-schreiben/format]
open_in: /apps
open_in_label: Apps
keywords: [apps, app catalog, template, nextcloud, gitea, vaultwarden, paperless, immich, wordpress, signed, catalog]
updated: 0.4.0
questions: Which apps can I install with one click? | What does “signed” mean for a catalog?
---

Under **Apps** you find ready-made stacks: templates that CON10ER turns into a normal Compose stack with a few inputs. You fill in a form, check the preview and install. Afterwards the app is a stack like any other – with revisions, secrets, domain and backup.

## The apps use official images {#images}

CON10ER does not ship third-party software. Every template uses the **official image** of its maker, always with a fixed tag (never `latest`). Only when you install does the host pull the image from the maker's registry. You decide deliberately which software runs.

## The official catalog {#offiziell}

The official catalog is part of CON10ER. It contains twelve apps:

| App | Category | For |
|---|---|---|
| Nextcloud | Productivity | Files, calendars and contacts (with PostgreSQL and Redis) |
| Gitea | Development | Git server with a web interface (with PostgreSQL) |
| Vaultwarden | Security | Password manager for the Bitwarden apps |
| Paperless-ngx | Productivity | Scan and search documents (with PostgreSQL and Valkey) |
| Immich | Media | Photos and videos |
| Uptime Kuma | Operations | Uptime status page and checks |
| PostgreSQL | Databases | A database of its own for other applications |
| Redis | Databases | Cache and queue |
| Mosquitto | Smart home | MQTT broker with user and password |
| Home Assistant | Smart home | Home automation |
| Jellyfin | Media | Media server |
| WordPress | Web | Website and blog (with MariaDB) |

The tile shows the version of the app and how often it is installed in your tenant.

## Signed {#signiert}

The official catalog is **signed with an ed25519 key of the CON10ER project**. At start the server checks the signature and every file of the catalog; if something does not match, it does not use the catalog and shows the error under **Catalogs**. “signed” means: the templates are exactly as the project published them.

Newer versions of the official catalog come with every update of CON10ER. To update in between, set `CON10ER_APP_CATALOG_URL` to the address of a signed catalog bundle; CON10ER fetches it every six hours and only takes it when the signature is valid and the version is newer.

## Search and filter {#filter}

At the top you search by name and description, below you filter by category. **Catalog** limits the list to the official or one of your own catalogs. Catalogs from Git are described under [Your own catalogs](hb:app-vorlagen/eigene-kataloge).
