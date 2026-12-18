---
title: Your own catalogs from Git
summary: Your tenant's own app templates from a Git repository – with credentials, optionally signed. Part of Pro.
order: 40
runtimes: [docker]
related: [vorlagen-schreiben/format, vorlagen-schreiben/signieren, git/zugangsdaten, lizenz/editionen]
open_in: /apps
open_in_label: Apps
keywords: [own catalog, git catalog, company catalog, repository, signature, public key, unsigned, pro, app_catalog_git]
updated: 0.4.0
questions: How do I add our own template catalog?
---

With the **Pro** edition (licence value `app_catalog_git`) you add your own catalogs from Git. A catalog belongs to **one tenant**: other tenants see neither the catalog nor its templates.

## Add a catalog {#hinzufuegen}

Under **Apps › Catalogs › Add catalog from Git** you enter:

- the **repository URL** (https:// or SSH) and optionally a **branch or tag**,
- the **directory** that holds `catalog.yaml` (empty = root),
- **Git access entries from the vault** of your tenant for private repositories (see [Credentials](hb:git/zugangsdaten)),
- optionally a **public signing key** (`ed25519:…`).

CON10ER reads the repository at once, then every six hours and on click (arrow icon). This needs the permission `git:manage`.

## Signed or not {#signatur}

Without a key CON10ER checks no signature. The catalog works but visibly carries the hint **unsigned**, and every template from it shows a warning when you install. With a key CON10ER **only accepts it signed**; it reports a wrong or missing signature and keeps the last valid state. How to sign is described under [Signing](hb:vorlagen-schreiben/signieren).

## Without a licence {#lizenz}

When the licence lapses, your own catalogs stay visible but can no longer be changed, read again or used for new installations. Installed stacks keep running.
