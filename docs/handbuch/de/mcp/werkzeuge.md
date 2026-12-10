---
title: Was externe Assistenten können
summary: Die Werkzeuge von CON10ER für Chat, MCP und API – was sofort läuft, was eine Freigabe braucht und was bewusst fehlt.
order: 20
related: [mcp/einrichten, assistent/freigaben, assistent/einstellungen]
open_in: /settings?tab=assistant&sub=tools
open_in_label: Werkzeuge
keywords: [werkzeuge, tools, mcp tools, handbook.search, handbook.read, propose_plan, list_containers, stack_deploy, freigabe]
updated: 0.2.0
---

Über MCP, den Chat und die API stehen dieselben Werkzeuge bereit. Ein Werkzeug erscheint nur, wenn das Konto das nötige Recht hat. Die vollständige Liste mit Beschreibungen zeigt **Einstellungen › KI-Assistent › Werkzeuge**.

## Lesen (läuft sofort) {#lesen}

- `handbook.search`, `handbook.read`: dieses Handbuch durchsuchen und lesen.
- `list_environments`, `get_host_stats`: Hosts und ihre Auslastung.
- `list_containers`, `get_container`, `get_container_logs`: Container, Details und Logs.
- `list_stacks`, `get_stack`: Stacks mit Compose-Datei (ohne Secret-Werte).
- `list_images`, `list_scans`, `get_scan`: Images und Schwachstellen.
- `list_jobs`, `get_job`, `list_backup_policies`: Jobs und Backup-Status.
- `get_approval`: Stand einer Freigabe.

## Ändern (nach Freigabe) {#aendern}

- Container starten, stoppen, neu starten; entfernen (zerstörend).
- `stack_update_draft`, `stack_deploy`, `stack_redeploy`: Compose ändern und deployen.
- `image_pull`, `scan_image`, `backup_run`, `job_create`.
- `propose_plan`: mehrere Schritte als einen Plan vorschlagen.

Ändernde Werkzeuge führen nichts aus. Sie antworten mit der ID einer Freigabe-Anfrage; den Stand liefert `get_approval`.

## Was bewusst fehlt {#fehlt}

Terminals, Dateizugriff, Secret-Werte, Benutzer, Rollen, Tokens und Einstellungen gibt es für Assistenten nicht. Auch Backup-Ziele anlegen und Host-Schlüssel bestätigen bleibt Menschen vorbehalten. Der Assistent erklärt dir diese Schritte mit dem Handbuch und nennt sie als Aufgabe für dich.
