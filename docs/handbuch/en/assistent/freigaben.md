---
title: Approvals and plans
summary: The assistant's changes are plans made of steps. You approve all or single steps and choose the time – right away or in a maintenance window.
order: 30
related: [assistent/regeln, assistent/einstellungen, zugriff/benutzer-und-rollen]
open_in: /approvals
open_in_label: Approvals
keywords: [approval, plan, step, four eyes, level, risk, reject, time]
updated: 0.2.0
---

If the assistant wants to change something, it creates a **plan**. It shows up in the chat, in the bell at the top right and under **Approvals**.

## Review a plan {#pruefen}

Every step shows what happens, on which host and with which risk. For Compose changes you see the difference as a diff. Steps CON10ER adds itself (backup before, healthcheck after) are marked.

## Approve {#freigeben}

- **Approve all:** the whole plan runs.
- **Only approve step 1 + 2:** the steps build on each other; you always approve the first n. The rest stays as an open approval.
- **Choose a time:** right away, in a maintenance window or at a time of your own.
- **Reject:** nothing happens.

## Levels {#stufen}

Every tool belongs to a level:

| Level | Examples | Default |
|---|---|---|
| Read | look at containers, logs, stacks, scans, handbook | automatic |
| Change | start, stop, edit Compose, deploy, start backups | approval by 1 person |
| Destructive | remove containers | approval by 2 people |
| Blocked | terminals, files, secrets, users, tokens, settings | never allowed |

You set the levels under **Settings › AI assistant › Approval levels**, as well as after how many minutes open approvals expire.

## Rules for approvals {#regeln}

- Nobody approves their own request.
- Service accounts and API tokens never approve.
- Whoever approves needs `approval:decide` and the permissions of every step.
- Four eyes means: two different people.

## Steps only for people {#menschen}

Some things only a person may do, for example comparing an SFTP target's fingerprint with the provider's details or adding a public key at the provider. The assistant names such steps explicitly as a task for you; they aren't part of the plan CON10ER runs.
