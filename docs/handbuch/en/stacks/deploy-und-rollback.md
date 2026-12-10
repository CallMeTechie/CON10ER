---
title: Deploy and rollback
summary: What happens on a deploy, how to read the preview, pull images and go back to an earlier revision with one click.
order: 40
runtimes: [docker]
related: [stacks/stack-anlegen, schwachstellen/richtlinien, assistent/regeln]
open_in: /stacks
open_in_label: Stacks
keywords: [deploy, roll out, rollback, roll back, revision, preview, pull, update images, take down]
updated: 0.2.0
questions: What exactly happens on a deploy? | How do I roll back to the previous version?
---

**Deploying** means: CON10ER writes the files to the host and runs `docker compose up`. Every successful deploy is saved as a **revision**.

## Check and deploy {#deploy}

Click **Check & deploy** in the stack. Before anything happens, the dialog shows:

1. Whether the file is valid (syntax and schema).
2. Whether the images are scanned and the scan policy is met.
3. **What the deploy does:** which services are created, updated or removed.

Optionally enter a comment that goes into the revision. Then start the deploy and watch the progress live.

## Pull images first {#images-laden}

With **Pull images first** CON10ER loads the newest images of the tags in use before starting (`docker compose pull`). Without this option Docker uses the images already on the host.

> [!TIP]
> Fixed tags like `postgres:17.2` make deploys predictable. With `latest` you never know exactly which version you get.

## Revisions and rollback {#rollback}

Under **History** you see all revisions with time, person and comment. **Roll back** deploys an older revision again. It is saved as a new revision, and the draft in the editor gets its content.

> [!WARNING]
> A rollback only resets the Compose file, not the data in volumes. If an update converted the database, you need a backup for that.

## More actions {#aktionen}

- **Pull images:** loads the newest images (`docker compose pull`). They take effect with the next deploy or with **Recreate**.
- **Recreate:** creates the containers of the active revision anew, for example after an image update.
- **Take down:** removes containers and networks (`docker compose down`). The stack stays in CON10ER.
- **Delete stack …:** removes the stack from CON10ER, optionally taken down first and with its named volumes.
