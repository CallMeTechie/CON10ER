---
title: What external assistants can do
summary: CON10ER's tools for chat, MCP and API – what runs right away, what needs an approval and what is missing on purpose.
order: 20
related: [mcp/einrichten, assistent/freigaben, assistent/einstellungen]
open_in: /settings?tab=assistant&sub=tools
open_in_label: Tools
keywords: [tools, mcp tools, handbook.search, handbook.read, propose_plan, list_containers, stack_deploy, approval]
updated: 0.2.0
---

MCP, the chat and the API offer the same tools. A tool only shows up if the account has the required permission. **Settings › AI assistant › Tools** shows the full list with descriptions.

## Read (runs right away) {#lesen}

- `handbook.search`, `handbook.read`: search and read this handbook.
- `list_environments`, `get_host_stats`: hosts and their load.
- `list_containers`, `get_container`, `get_container_logs`: containers, details and logs.
- `list_stacks`, `get_stack`: stacks with Compose file (without secret values).
- `list_images`, `list_scans`, `get_scan`: images and vulnerabilities.
- `list_jobs`, `get_job`, `list_backup_policies`: jobs and backup status.
- `get_approval`: state of an approval.

## Change (after approval) {#aendern}

- Start, stop, restart containers; remove (destructive).
- `stack_update_draft`, `stack_deploy`, `stack_redeploy`: change Compose and deploy.
- `image_pull`, `scan_image`, `backup_run`, `job_create`.
- `propose_plan`: propose several steps as one plan.

Changing tools don't run anything. They answer with the ID of an approval request; `get_approval` returns its state.

## Missing on purpose {#fehlt}

Terminals, file access, secret values, users, roles, tokens and settings aren't available to assistants. Creating backup targets and confirming host keys also stays with people. The assistant explains these steps with the handbook and names them as a task for you.
