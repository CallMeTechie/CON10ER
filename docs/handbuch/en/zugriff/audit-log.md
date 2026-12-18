---
title: Audit log
summary: Every action is in the audit log with person, time and result. A hash chain shows whether someone changed entries.
order: 50
related: [zugriff/benutzer-und-rollen, container/logs-und-terminal, assistent/ueberblick]
open_in: /settings/tenant/audit
open_in_label: Tenant audit log
keywords: [audit, audit log, log, traceability, hash chain, integrity, who did, recording]
updated: 0.2.0
---

The **audit log** answers the question: who did what and when? Every change, every sign-in and every access by the AI assistant is in it.

## Read entries {#lesen}

Every entry shows time, actor, action (such as `stack.deploy`), target and result. Filters help by person, action or period. You recognise the assistant's actions by the actor `assistant:<account>`, automatic actions by `system`.

## Verify integrity {#integritaet}

The entries form a hash chain: every entry contains a fingerprint of the previous one. **Verify integrity** tells you whether someone changed the database afterwards.

## Terminal recordings {#aufzeichnungen}

Container and host terminals are recorded. In the audit log you play them back like a video.

Whoever has `audit:read` may read it, for example the Administrator and Auditor roles.
