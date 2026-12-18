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

If the assistant wants to change something, it creates a **plan**. It shows up in the chat, in the **inbox** at the top right and under **Approvals**.

## Review a plan {#pruefen}

Every step shows what happens, on which host and with which risk: **low**, **medium**, **high** or **critical**. Steps you do yourself are marked **YOU**. For Compose changes you see the difference as a diff. Steps CON10ER adds itself (backup before, healthcheck after) are marked. Secrets in a plan only appear as “[versiegelt]” (sealed).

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
| Critical | remove containers or volumes, restore, server update, users and role bindings | approval by 1 person; with the four-eyes rule by people allowed to grant four-eyes approvals |
| Blocked | terminals, files, secret values, tokens, role definitions, sign-in, kill switch | never allowed |

You set the levels under **Settings › Tenant › AI assistant › Approval levels**, as well as after how many minutes open approvals expire.

## Rules for approvals {#regeln}

- Nobody approves their own request.
- Service accounts and API tokens never approve.
- Whoever approves needs `approval:decide` and the permissions of every step.
- Four eyes are off by default; where they apply and who may approve is described under [Four-eyes approvals](hb:zugriff/vier-augen).

## Steps only for people {#menschen}

Some things only a person may do, for example comparing an SFTP target's fingerprint with the provider's details, entering a token or running the agent command on a host. Such steps are marked **YOU** in the plan. You approve them like any other step.

When execution reaches a YOU step, **the plan pauses** and waits for you. In the chat and on the approval's page you see what to do, with a link to the right place:

- **Confirm a host key:** **Fetch**, compare the fingerprint with the provider's, tick the box and **Confirm and continue**.
- **Enter a value**, such as a restic password or token: enter it or **Generate**, then **Save and continue**. The value is stored encrypted and only handed to the step that needs it – never to the assistant.
- **Do something**, such as adding the public key at the provider: do it, then **Done – continue**. Some things CON10ER notices itself, for example when a new agent connects.

YOU steps are done by whoever requested the plan or could approve it – always a signed-in person, never a service account. They don't count against the daily limit. If you need longer, the plan stays paused; you can cancel it on the approval's page.
