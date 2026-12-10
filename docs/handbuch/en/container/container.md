---
title: Manage containers
summary: Find, start, stop, restart and remove containers – and understand what the details in the list mean.
order: 10
runtimes: [docker]
related: [container/logs-und-terminal, container/dateien, stacks/was-ist-ein-stack, zugriff/benutzer-und-rollen]
open_in: /containers
open_in_label: Containers
keywords: [container, start, stop, restart, remove, pause, status, healthcheck, ports]
updated: 0.2.0
questions: Why does my container keep restarting? | Which containers use the most memory?
---

Under **Containers** you see all containers of your hosts with status, image, ports and the stack they belong to. At the top left you choose whether you see all hosts or just one.

## Reading the list {#liste}

- **Status:** running, paused, stopped or restarting. A healthcheck also shows whether the application inside is healthy.
- **Image:** the container's template. A hint shows when there is an update.
- **Ports:** which ports of the host point to the container.
- **Stack:** if the container belongs to a stack, it's best managed there.

The search field filters by name, image or label.

## Actions {#aktionen}

From a container's menu or on its detail page:

- **Start**, **Stop**, **Restart**
- **Pause** and **Unpause**: freezes all processes without ending the container.
- **Kill**: like a power cut for the container. Only use it when stopping hangs.
- **Remove**: deletes the container. Optionally its anonymous volumes are deleted too.

> [!WARNING]
> Better remove containers of a stack through the stack. Otherwise the next deploy simply creates them again.

CON10ER protects its own containers: you can't stop or remove the server container here.

## The detail page {#details}

Clicking the name opens the detail page with the tabs **Overview**, **Logs & terminal**, **Files**, **Environment**, **Network & volumes**, **Statistics** and **Inspect**. Values of environment variables are hidden, because they often contain passwords.

## Who may do what {#rechte}

Every action has its own permission, for example `container:start` or `container:remove`. The Viewer role only looks, the Operator may do everything. More in [Users and roles](hb:zugriff/benutzer-und-rollen).
