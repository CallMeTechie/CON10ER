---
title: Files and volumes
summary: Use the file browser to view, edit, upload and download files in containers and volumes.
order: 30
runtimes: [docker]
related: [stacks/volumes-und-bind-mounts, backups/grundlagen, container/container]
open_in: /volumes
open_in_label: Volumes
keywords: [files, file browser, volume, upload, download, editor, edit config]
updated: 0.2.0
---

The file browser lives in the container's **Files** tab and behind **Browse** for volumes. It also works for stopped containers and through agents.

## What you can do {#funktionen}

- Browse folders and read files.
- Edit text files up to 1 MiB in the editor and save with Ctrl+S.
- Upload and download files, folders as `.tar.gz`.
- In volumes, also delete and rename.

Deleting and renaming don't work in containers, because Docker offers nothing for it. Better edit such files in the volume.

## How CON10ER works in a volume {#volumes}

For volumes CON10ER briefly starts a small helper container (`busybox`) without network that mounts the volume. For reading it is mounted read-only. The helper container is removed afterwards.

> [!WARNING]
> Don't change files of running databases by hand. Stop the application first or use its own tools.

## Permissions {#rechte}

`file:read` allows reading and downloading, `file:write` everything else. Viewer, Auditor and Assistant have no file access, because files can contain secrets. With `CON10ER_FILES_READ_ONLY=true` you forbid changes for everyone.
