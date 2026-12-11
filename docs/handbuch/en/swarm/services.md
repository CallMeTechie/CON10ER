---
title: Services
summary: Look at services on a swarm, scale them, update them to a new image, roll them back and follow the logs of all tasks live.
order: 10
runtimes: [swarm]
related: [hosts/swarm, swarm/stacks, swarm/configs-und-secrets]
open_in: /swarm/services
open_in_label: Services
keywords: [service, task, replicas, scale, rolling update, rollback, roll back, update paused, global, replicated, service logs]
updated: 0.2.0
questions: How do I scale a service? | How do I roll back an update? | Why does it say “Task does not start”?
---

A **service** describes which image should run how often in the swarm. Every running copy is called a **task**. The swarm spreads the tasks over the nodes and starts them again when one fails.

## The Services page {#seite}

Pick your swarm in the switcher at the top and click **Services**. [Open in CON10ER: Services](app:/swarm/services)

- **At the top** you see up to three nodes with state, availability and reserved resources. Next to them are the stacks with their revision.
- **The table** shows each service with stack, image, replicas (running/desired), published ports and the state of the last update. The search field filters by service, image and stack.
- **Below** are the selected service with its tasks and, on the right, its logs. Click a service in the table to select it.

The page refreshes every five seconds.

## What the Update column means {#update-status}

| Shown | Meaning |
|---|---|
| **up to date** | All tasks run the current state. |
| **Updating · 2 of 3** | The swarm replaces the tasks one after another; two already run the new state. |
| **Update paused** | A new task failed and the service is set to “pause on failure”. |
| **Rolling back** | The swarm returns to the previous state. |
| **rolled back · 12:40** | The last update was rolled back, by you or automatically. |
| **Task does not start** | Fewer tasks run than desired and a task failed in the last minutes. The reason shows as a tooltip and in the task list. |

Common reasons for “Task does not start” are an image the node cannot pull, a port already in use or a placement rule no node meets.

## Scale and update the image {#aendern}

In the area below the table, set the number of replicas with − and + under **Scale**. Under **Update image**, enter a new image such as `ghcr.io/acme/web-api:3.2.1`. **Apply** takes both over.

The swarm rolls out a new image according to the update settings of the service. The line under the name sums them up, for example “Rolling update · 1 at a time · 10 s pause · roll back on failure”. You set them in the stack, under `deploy.update_config`.

Global services run exactly once on every node. They cannot be scaled.

## Roll back, resume, restart {#zurueckrollen}

- **Roll back to 3.2.0** returns the service to its previous state. The button appears as soon as there is a previous state.
- **Resume update** appears when the swarm paused an update. Afterwards, roll back points to the state that is paused now. If you want the old image back, roll back first.
- **Restart** replaces all tasks one after another with new ones using the same settings, for example to load changed configs.

> [!NOTE]
> A running update cannot be halted through the Docker API. Only the swarm itself pauses it, when a new task fails and `failure_action: pause` applies.

## Tasks and logs {#logs}

The task list shows each task with node, state, image version and how long it has been in that state. In addition you see the three most recently finished tasks, such as those an update just replaced.

On the right, the **logs of all tasks** run live, newest first. Each line starts with the task, for example `web_api.2`. **Choose task** shows a single task, **Download** saves the logs as a text file. You need the permission `container:logs` for logs.

## Create and remove a service {#anlegen}

**Create service** starts a single image as a service: name, image, mode, replicas, one published port (`8080:80`), environment variables and overlay networks. For several services that belong together, better deploy a [stack](hb:swarm/stacks).

Use the trash can next to the name of a service to remove it. If the service belongs to a stack, the next deploy of the stack creates it again.
