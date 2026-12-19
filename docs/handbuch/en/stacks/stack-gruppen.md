---
title: Stack groups
summary: Show stacks that belong together in one group – for example CON10ER, relay and shop as “CON10ER-Plattform”. A group only changes the view; the stacks stay separate.
order: 25
runtimes: [docker, podman]
related: [stacks/was-ist-ein-stack, container/container, domains/projekt]
open_in: /stacks
open_in_label: Stacks
keywords: [group, stack group, grouping, belong together, platform, project, compose project, organise, filter, collapse, no group]
updated: 0.8.1
questions: How do I show stacks that belong together? | Can I merge several stacks into one? | Put con10er-relay into the group CON10ER-Plattform
---

Some applications consist of several stacks that stay separate because they are updated independently – for example CON10ER itself (`con10er`), the relay (`con10er-relay`) and the shop (`con10er-shop`). A **stack group** lets you see them together at a glance.

> [!HINWEIS]
> A group **only changes the view**. It does not merge stacks and changes no compose.yaml, networks or deploys. Every stack is still deployed, stopped and deleted on its own.

## Put a stack into a group {#zuordnen}

1. Open [Stacks](app:/stacks) and pick the host.
2. In the stack’s row, click **Group** › **Add to group…**.
3. Pick an existing group from the list or type a new name, e.g. `CON10ER-Plattform`. Case does not matter: `con10er-plattform` ends up in the same group.
4. Click **Assign**.

Compose projects CON10ER does not manage can be grouped too – such as the **CON10ER itself** entry created by `install.sh`. If you adopt such a project as a stack later, it keeps its group, because the assignment belongs to the host and the project name.

A stack is in at most one group. **Move to another group…** changes it, **Remove from group** takes it out. A group without stacks disappears by itself.

## What the list looks like {#liste}

As soon as a stack of the host is in a group, the list is structured:

- Every group has a **header row** with its name, the number of stacks and a **combined state**. The worst state wins: “1 failed” (last operation failed), “1 partial”, “1 stopped”, “1 draft” or “all running”.
- Clicking the name **collapses** or expands the group. CON10ER remembers this for your account in this browser.
- Stacks without a group are listed last under **No group**.
- The filter **Group: …** shows a single group (or only the stacks without a group).

The **…** menu in the header row renames a group or **dissolves** it. Dissolving only removes the grouping; the stacks stay unchanged and are listed under “No group” afterwards.

Inside a stack, the group is shown as a chip next to the name. Clicking it opens the stack list with all stacks of that group.

## Groups across hosts {#hosts}

Groups belong to the whole tenant. A group can contain stacks on several hosts: if you put one stack on each of two hosts into `CON10ER-Plattform`, it is the same group. The stack list always shows one host; the header row says how many stacks of the group are on other hosts.

## Containers by group {#container}

Under [Containers](app:/containers), choose **Group by: Group**. The containers are then listed under their group and within it by stack: group › stack › containers. **Group by: Stack** stays the default; the browser remembers your choice.

## Permissions, assistant and API {#rechte}

- Everyone with `stack:read` sees groups; a group does not show you stacks on hosts you cannot see.
- Assigning and removing needs `stack:write` on the stack’s host; renaming and dissolving needs `stack:write` on every host with stacks of the group.
- Every change is in the audit log (`stack.group.set`, `stack.group.clear`, `stack.group.rename`, `stack.group.delete`).
- The assistant has the tools `list_stack_groups`, `stack_group_set` (“Put con10er-relay into the group CON10ER-Plattform”), `stack_group_clear`, `stack_group_rename` and `stack_group_delete`.
- REST API: `GET /stack-groups`, `PUT`/`DELETE /environments/{envId}/compose-projects/{project}/group`, `PATCH`/`DELETE /stack-groups/{groupId}`.

The number of stacks on the dashboard and licence limits still count every stack on its own; groups change nothing there.
