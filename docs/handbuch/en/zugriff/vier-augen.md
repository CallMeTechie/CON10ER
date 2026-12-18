---
title: Four-eyes approvals
summary: You decide where a second person has to agree – by default four eyes are off everywhere.
order: 65
related: [assistent/freigaben, zugriff/host-terminal, zugriff/benutzer-und-rollen]
open_in: /settings/tenant/approvals
open_in_label: Approvals & four eyes
keywords: [four eyes, four-eyes, approval, second person, request, deploy, restore, host terminal]
updated: 0.4.3
---

**Four eyes** means a second person has to agree before something happens. This is **off everywhere by default**. An administrator switches it on only where it really protects.

## Rules {#regeln}

Under **Settings › Tenant › Approvals & four eyes** there are five switches per tenant:

| Rule | What it holds back |
|---|---|
| Host terminal | opening a shell on a host |
| Deploys on certain hosts or tags | deploying stacks, applying Git, rolling back, starting, stopping, restarting or removing them, including the deploy after a domain change – on every host or only on hosts with certain labels (e.g. `env=prod`) |
| Critical plans of the AI assistant | plans with steps of the level critical |
| Restore a backup | restore in place or into a new volume |
| AI write actions with vault access | write actions of the assistant or MCP (e.g. a pull request on GitHub) with a vault entry that requires approval for write actions – see [GitHub token for the assistant](hb:tresor/ki-github#freigabe) |

Per rule you set when a request expires (default 24 hours).

## Who may approve {#wer}

An administrator decides in the **user profile** who may grant four-eyes approvals: **May grant four-eyes approvals**. Only these people approve, and **nobody approves their own request**. Whoever approves also needs the permissions of every step.

## How a request runs {#ablauf}

When a rule applies, nothing happens at once. CON10ER files a **request**; it shows up under **Approvals**, in the **inbox** and through notifications. After the approval CON10ER runs the action with the permissions of the person who asked. For the host terminal the approval opens the terminal of the host for one hour. Automatic deploys (Git webhook, Git polling, image auto-update) do not deploy themselves under the rule: CON10ER files a request in the name of the person who set up Git or the job, and notifies.

When you give a stack a domain ([domain wizard](hb:domains/projekt) or tool `domains_apply`), CON10ER saves the routes and the new revision at once; only the deploy waits for the approval. The stack's **Domains** tab then shows "waits for approval" with a link to the request. A plan of the assistant with this deploy needs a four-eyes approval from the start.

Plans the assistant makes on its own (MCP, API) need two approving people; requests of a person (also from the chat) one further person.

## Edition {#edition}

Four-eyes approvals are part of the **Pro** edition. Without it the switches stay visible but cannot be switched on. When the licence lapses, rules that are on keep applying – a safety control never switches itself off.

## Existing installations {#update}

Until 0.3.0 critical plans of the assistant needed two people. Where that applied, the rule **Critical plans of the AI assistant** starts switched on after the update, and everybody who could approve plans until then may also grant four-eyes approvals. All other rules start switched off.
