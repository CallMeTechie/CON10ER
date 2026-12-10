---
title: Image updates
summary: CON10ER checks whether there are newer states for your images and can update stacks automatically.
order: 50
runtimes: [docker]
related: [schwachstellen/scans, stacks/deploy-und-rollback, betrieb/zeitplaene]
open_in: /images
open_in_label: Images
keywords: [update, image update, newer version, digest, auto-update, latest]
updated: 0.2.0
---

The **update check** asks the registry whether there is a newer state under an image's tag. Only the manifest is requested, nothing is downloaded.

## Check {#pruefen}

Click **Check for updates** under **Images** or create a schedule of the type “Image update check”. Results: up to date, update available, pinned (fixed digest), unknown (built locally) or error.

## Update automatically {#automatisch}

The job type **Stack auto-update** checks a stack's images and, on updates, deploys the active revision with freshly pulled images. The draft stays untouched. Schedule it weekly at night, for example.

> [!WARNING]
> Automatic updates can break applications, for example with new major versions. Use fixed tags like `postgres:17` instead of `latest` and back up first.

For every new state there is at most one notification `image.update_available`.
