---
title: Images, networks and clean-up
summary: Pull and remove images, look at networks and volumes and free up disk space with “Clean up”.
order: 40
runtimes: [docker]
related: [schwachstellen/image-updates, schwachstellen/scans, container/dateien]
open_in: /images
open_in_label: Images
keywords: [images, pull, networks, volumes, clean up, prune, disk space, dangling]
updated: 0.2.0
---

Besides containers, CON10ER shows the **images**, **networks** and **volumes** of every host.

## Images {#images}

With **Pull image** you load an image from a registry onto a host, for example `nginx:1.27`. For private registries add credentials first, see [Registries](hb:schwachstellen/registries). You can remove unused images.

## Networks and volumes {#netzwerke}

The lists show which containers use a network or volume. You can remove networks and volumes you no longer need. Open volumes with **Browse** in the [file browser](hb:container/dateien).

## Clean up {#aufraeumen}

**Clean up** removes what nobody needs any more on a host:

- Untagged images (leftover intermediate layers), optionally unused images with a tag too.
- Networks without containers.
- Unused volumes – named ones included.

> [!WARNING]
> Deleted volumes and their data are gone. Volumes of stopped or taken-down stacks count as unused too. Make a backup first.

You can clean up regularly with a schedule, see [Jobs and schedules](hb:betrieb/zeitplaene).
