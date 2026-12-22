---
title: Volumes and bind mounts
summary: Where the data of your stacks lives, when to use volumes and when bind mounts, and where relative paths point to on the host.
order: 50
runtimes: [docker]
related: [backups/richtlinien, container/dateien, stacks/was-ist-ein-stack]
open_in: /volumes
open_in_label: Volumes
keywords: [volume, bind mount, data, persistence, path, stacks directory, /opt/con10er/stacks]
updated: 0.2.0
---

Containers are replaceable, your data isn't. To survive an update, it lives outside the container: in a **volume** or a **bind mount**.

## Volumes {#volumes}

Docker manages a named volume itself. You only give it a name:

```yaml compose.yaml
services:
  db:
    image: postgres:17
    volumes:
      - db-data:/var/lib/postgresql/data
volumes:
  db-data:
```

Volumes are the best choice for databases and everything the application writes itself. CON10ER backs them up with a backup policy.

## Bind mounts {#bind-mounts}

A bind mount mounts a directory of the host, for example `./config:/config`. That is handy for configuration files you edit on the host.

## Where relative paths point to {#pfade}

Relative paths like `./config` point to `/opt/con10er/stacks/<stack>/config` on the target host. You can change the directory with `CON10ER_STACKS_HOST_DIR`. It must exist on the host and contain the files.

Docker reads these paths on the target host. `env_file`, `label_file` and `build` are different: Compose runs on the CON10ER server and reads them there. For security, only paths inside the directory of the stack are allowed, without variables. `include`, `extends` with `file` and `provider` are blocked. The easiest way is to enter values in the `.env` tab or as a secret.

> [!TIP]
> You can back up bind mounts too: in a backup policy you pick the bind mounts of a stack one by one, see [Backup policies](hb:backups/richtlinien).
