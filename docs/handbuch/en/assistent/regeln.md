---
title: Maintenance windows, limits and safety nets
summary: Decide when plans may run, how many actions per day are allowed and that changes are backed up before and deploys checked after.
order: 40
related: [assistent/freigaben, hosts/labels, backups/ziele]
open_in: /settings?tab=assistant&sub=rules
open_in_label: Execution rules
keywords: [maintenance window, daily limit, limit, backup before, healthcheck, roll back, execution rules, safety net]
updated: 0.2.0
---

Under **Settings › AI assistant › Execution rules** you decide when and how much the assistant may change. The rules apply to chat, MCP and API alike.

## Maintenance windows {#wartungsfenster}

A **maintenance window** is a period, such as “Sun 02:00–04:00”, in which approved plans may run. Windows can apply to all hosts or only to hosts with certain labels. When approving you pick the next window as the time.

- If a plan hasn't run by the end of the window, the approval expires and you get a message.
- Optionally you may pick “right away” outside the windows too, but only with a second approval.

[Open in CON10ER: Execution rules](app:/settings?tab=assistant&sub=rules)

## Daily limit {#tageslimit}

The **daily limit** caps how many changing actions run per day. Reading doesn't count. A new day starts at 00:00. When the limit is reached, CON10ER pauses or cancels plans and notifies the administrators.

## Safety nets {#sicherheitsnetze}

- **Backup before changes:** before every changing step CON10ER backs up the affected volumes and the Compose file to a target of your choice. The step appears in the plan and can't be deselected.
- **Roll back on a failed healthcheck:** after a deploy CON10ER checks the containers. If the healthcheck fails, it rolls back to the previous revision.

> [!TIP]
> Set up a backup target first, then the safety net. Without a target CON10ER can't back up before changes.
