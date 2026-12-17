---
title: New template versions
summary: When a template gets a new version, CON10ER shows it at the stack – with the diff of compose.yaml and .env. Taking it over becomes a new revision.
order: 30
runtimes: [docker]
related: [app-vorlagen/installieren, stacks/deploy-und-rollback]
open_in: /apps
open_in_label: Apps
keywords: [update, new version, update template, diff, revision, take over, app update]
updated: 0.4.0
questions: How do I update an installed app?
---

CON10ER remembers which template and version a stack comes from. When the catalog has a newer version, it is listed under **Apps › New versions** and shown as a hint at the top of the stack.

## View changes {#diff}

**View changes** shows the difference between the current draft and the new version – for `compose.yaml` and `.env`. Your values stay, existing secrets too; when the new version needs further secrets, CON10ER generates and names them.

If you edited `compose.yaml` by hand since the installation, CON10ER warns: the new version replaces these changes. Earlier revisions stay for a rollback.

## Take over {#uebernehmen}

**Take over and deploy** writes the new version into the draft and deploys it as a new revision – the normal way with scan policy and four-eyes rule. **Draft only** changes only the draft. The assistant checks for new versions with `app_update_check` and `app_stack_get` and takes them over as a plan with `app_update_apply`.
