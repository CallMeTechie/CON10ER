---
title: Graphical editor
summary: Add and connect services, volumes and networks with a few clicks. CON10ER writes the compose.yaml for you and keeps comments and order.
order: 30
runtimes: [docker]
related: [stacks/stack-anlegen, git/zurueckschreiben, stacks/volumes-und-bind-mounts]
open_in: /stacks
open_in_label: Stacks
keywords: [graphical, editor, graph, inspector, add service, without yaml, drag and drop]
updated: 0.2.0
---

In the **Graphical** tab you see your stack as a picture: services, volumes and networks as boxes, connected by lines. You can edit there too.

## Add {#hinzufuegen}

- **+ Service** creates a new service. Enter a name and an image.
- **+ Volume** and **+ Network** create named volumes and networks.
- Connect a service to a volume to mount it.

## The inspector {#inspektor}

When you click a service, **Edit service** opens on the right. There you change:

- image and tag
- ports (**+ Port**) as host port to container port
- environment variables (**+ Variable**)
- volumes and networks
- dependencies on other services
- the restart policy, for example `unless-stopped`

## What happens to your file {#yaml}

Every change goes straight into the `compose.yaml`. Comments, order and formatting of your file are kept. At the top you see how many changes to the YAML are pending. CON10ER remembers the position of the boxes per stack.

> [!TIP]
> Switch back and forth between **Graphical** and the YAML editor. Both show the same draft.

If the stack comes from Git, write the changes back with **Commit to repository**, see [Write changes back](hb:git/zurueckschreiben).
