---
title: The app catalog
summary: Ready-made stacks from templates – Nextcloud, Gitea, Vaultwarden, Paperless-ngx and more. What the official catalog contains, what “signed” means and where the images come from.
order: 10
runtimes: [docker]
related: [app-vorlagen/installieren, app-vorlagen/eigene-kataloge, vorlagen-schreiben/format]
open_in: /apps
open_in_label: Apps
keywords: [apps, app catalog, template, nextcloud, gitea, vaultwarden, paperless, immich, wordpress, signed, catalog]
updated: 0.11.0
questions: Which apps can I install with one click? | What does “signed” mean for a catalog?
---

Under **Apps** you find ready-made stacks: templates that CON10ER turns into a normal Compose stack with a few inputs. You fill in a form, check the preview and install. Afterwards the app is a stack like any other – with revisions, secrets, domain and backup.

## The apps use official images {#images}

CON10ER does not ship third-party software. Every template uses the **official image** of its maker, always with a fixed tag (never `latest`). The only exception is BookStack: the project offers no image of its own and its documentation points to the LinuxServer.io image, which the template uses. The CON10ER project builds the image of the [Dev-Box](hb:app-vorlagen/dev-box) itself. Only when you install does the host pull the image from the maker's registry. You decide deliberately which software runs.

## The official catalog {#offiziell}

The official catalog is part of CON10ER. It contains 42 apps:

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
| Stirling-PDF | Productivity | Edit, convert and merge PDFs |
| BookStack | Productivity | Wiki in books (with MariaDB; LinuxServer.io image, see below) |
| Vikunja | Productivity | Tasks and kanban (with PostgreSQL) |
| Joplin Server | Productivity | Sync for Joplin notes (with PostgreSQL) |
| Mealie | Productivity | Recipes, meal plans, shopping lists |
| FreshRSS | Productivity | Feed reader for RSS and Atom |
| Matrix Synapse | Communication | Matrix server (with PostgreSQL, optionally Element Web) |
| Mattermost | Communication | Team chat (with PostgreSQL) |
| Rocket.Chat | Communication | Chat for teams and communities (with MongoDB) |
| Forgejo | Development | Git server (with PostgreSQL) |
| Woodpecker CI | Development | CI/CD for Gitea, Forgejo and GitHub |
| Docker Registry | Development | Your own registry with login |
| n8n | Development | Workflows and automation |
| Grafana | Operations | Dashboards and alerts |
| Prometheus | Operations | Collect and query metrics |
| Loki | Operations | Collect and search logs |
| Dozzle | Operations | Live container logs in the browser |
| Homepage | Operations | Start page for your services |
| Navidrome | Media | Music streaming |
| Audiobookshelf | Media | Audiobooks and podcasts |
| AdGuard Home | Security | DNS ad blocker (port 53, see [special requirements](hb:app-vorlagen/besondere-anforderungen#port-53)) |
| Pi-hole | Security | DNS ad blocker (port 53) |
| WireGuard (wg-easy) | Security | VPN with a web interface (UDP port, see [WireGuard](hb:app-vorlagen/besondere-anforderungen#wireguard)) |
| authentik | Security | Single sign-on (with PostgreSQL) |
| Node-RED | Smart home | Flows for smart home and IoT |
| Zigbee2MQTT | Smart home | Zigbee devices over MQTT (USB adapter, see [USB devices](hb:app-vorlagen/besondere-anforderungen#usb)) |
| Ghost | Web | Blog and newsletter (with MySQL) |
| MariaDB | Databases | MySQL-compatible database |
| DispliX | Productivity | Digital signage, door signs and screen sharing (with PostgreSQL; commercial, needs a licence key, see [DispliX](hb:app-vorlagen/besondere-anforderungen#displix)) |
| Dev-Box (Debian) | Development | Debian for the terminal, prepared for Claude Code, with the GateControl agent (see [Dev-Box](hb:app-vorlagen/dev-box)) |

The tile shows the logo of the app (otherwise its abbreviation), its version and how often it is installed in your tenant. The logos are part of the signed catalog and come from the official sources of the projects. Apps with special requirements – UDP ports, port 53, USB devices, host network – show a hint on the install page; more under [Apps with special requirements](hb:app-vorlagen/besondere-anforderungen).

## Apps in CON10ER Cloud {#cloud}

As a customer of **CON10ER Cloud** you install 28 of the 42 apps right there. Paperless-ngx, Immich and Audiobookshelf then keep their files in volumes, and you upload documents, photos and audiobooks in the browser. DispliX runs there without DispliX Share, because the relay needs ports of its own.

These apps run **on your own hosts only**:

| Apps | Why |
|---|---|
| Jellyfin, Navidrome | read films or music from a folder on the host |
| AdGuard Home, Pi-hole, WireGuard, Mosquitto | need a port of their own; CON10ER Cloud only has web addresses |
| Dozzle, Woodpecker CI | need the Docker socket |
| Home Assistant, Zigbee2MQTT | need devices or files of the host |
| Dev-Box | sets up a network of its own for GateControl |
| PostgreSQL, MariaDB, Redis | have no web interface and could not be reached by other stacks; add them to the Compose file of your application |

Without hosts of your own the catalog only shows what runs in CON10ER Cloud. CON10ER sorts catalogs of your own by the same rules.

## Signed {#signiert}

The official catalog is **signed with an ed25519 key of the CON10ER project**. At start the server checks the signature and every file of the catalog; if something does not match, it does not use the catalog and shows the error under **Catalogs**. “signed” means: the templates are exactly as the project published them.

Newer versions of the official catalog come with every update of CON10ER. To update in between, set `CON10ER_APP_CATALOG_URL` to the address of a signed catalog bundle; CON10ER fetches it every six hours and only takes it when the signature is valid and the version is newer.

## Search and filter {#filter}

At the top you search by name, description and keywords (e.g. “vpn”, “ad blocker”), below you filter by category. **Catalog** limits the list to the official or one of your own catalogs. Catalogs from Git are described under [Your own catalogs](hb:app-vorlagen/eigene-kataloge).
