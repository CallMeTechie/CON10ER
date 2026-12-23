---
title: What external assistants can do
summary: CON10ER's tools for chat, MCP and API – what runs right away, what needs an approval, which steps you do yourself and what is missing on purpose.
order: 20
related: [mcp/einrichten, assistent/freigaben, assistent/einstellungen]
open_in: /settings/tenant/assistant?sub=tools
open_in_label: AI assistant › Tools
keywords: [tools, mcp tools, handbook.search, handbook.read, propose_plan, human_step, you, backup_target_create, registry, schedule, notification, approval]
updated: 0.12.0
---

MCP, the chat and the API offer the same tools. Almost everything you operate in CON10ER an assistant can do too – with the same approvals, limits and audit log entries. A tool only shows up if the account has the required permission. **Settings › Server › AI connection › Tools** shows the full list with descriptions.

## Read (runs right away) {#lesen}

There are reading tools for every area, for example:

- `handbook.search`, `handbook.read`: search and read this handbook.
- `list_environments`, `get_environment`, `get_host_stats`: hosts, runtime (Docker, Podman) and load.
- `list_containers`, `get_container`, `get_container_logs`: containers, details and logs.
- `list_stacks`, `get_stack`, `list_stack_revisions`, `stack_validate`: stacks and their Compose files (without secret values).
- `list_images`, `list_scans`, `get_scan`, `list_scan_policies`: images, vulnerabilities and policies.
- `list_backup_targets`, `list_backup_policies`, `list_backup_snapshots`: backups.
- `list_schedules`, `list_notification_channels`, `list_registry_credentials`, `get_updates`, `get_server_tls`.
- `get_approval`, `list_approvals`: state of approvals, including which step is waiting for you.

## Change (after approval) {#aendern}

Over MCP and the API, changing tools do not run anything. They answer with the ID of an approval request; `get_approval` returns its state. Every step has a risk: low, medium, high or critical.

- **Containers and stacks:** start, stop, remove; create stacks, change Compose, deploy, set secrets, connect to Git.
- **Backups:** create and change targets (SFTP too) and policies, initialise the repository, back up, check, restore.
- **Images, networks, volumes:** pull, scan, remove, prune.
- **Schedules and jobs, notifications, registries, scan policies and exceptions.**
- **Hosts:** add via socket (e.g. Podman), Docker TCP with TLS or agent, change labels and location.
- **Server:** HTTPS settings, update settings; server update (high risk).
- **Users and groups:** disable, maintain groups and role bindings – always critical and never for the own account.
- `propose_plan`: propose several steps as one plan.

## Steps for you (YOU) {#du}

Some things only a person may do: compare the fingerprint of a host key with the provider's, enter a token or password, run the agent command on a host. Such steps are marked **YOU** in the plan. When execution reaches a YOU step, the plan waits until you have done it and then continues. More under [Approvals and plans](hb:assistent/freigaben#menschen).

You never give secrets to the assistant in the conversation: you enter them in the YOU step. They are stored encrypted and only handed to the step that needs them.

## Missing on purpose {#fehlt}

Terminals, file access in containers and volumes and showing secret values are not available to assistants. Signing in and second factors, tokens, service accounts, role definitions, identity providers, the kill switch and the assistant's own rules stay with people too – the assistant never raises its own permissions. Only people approve and complete YOU steps.
