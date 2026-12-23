---
title: Was externe Assistenten können
summary: Die Werkzeuge von CON10ER für Chat, MCP und API – was sofort läuft, was eine Freigabe braucht, welche Schritte du selbst erledigst und was bewusst fehlt.
order: 20
related: [mcp/einrichten, assistent/freigaben, assistent/einstellungen]
open_in: /settings/tenant/assistant?sub=tools
open_in_label: KI-Assistent › Werkzeuge
keywords: [werkzeuge, tools, mcp tools, handbook.search, handbook.read, propose_plan, human_step, du, backup_target_create, registry, zeitplan, benachrichtigung, freigabe]
updated: 0.12.0
---

Über MCP, den Chat und die API stehen dieselben Werkzeuge bereit. Fast alles, was du in CON10ER bedienst, kann auch ein Assistent – mit denselben Freigaben, Limits und Einträgen im Audit-Log. Ein Werkzeug erscheint nur, wenn das Konto das nötige Recht hat. Die vollständige Liste mit Beschreibungen zeigt **Einstellungen › Mandant › KI-Assistent › Werkzeuge**.

## Lesen (läuft sofort) {#lesen}

Lesende Werkzeuge gibt es für alle Bereiche, zum Beispiel:

- `handbook.search`, `handbook.read`: dieses Handbuch durchsuchen und lesen.
- `list_environments`, `get_environment`, `get_host_stats`: Hosts, Laufzeit (Docker, Podman) und Auslastung.
- `list_containers`, `get_container`, `get_container_logs`: Container, Details und Logs.
- `list_stacks`, `get_stack`, `list_stack_revisions`, `stack_validate`: Stacks und ihre Compose-Dateien (ohne Secret-Werte).
- `list_images`, `list_scans`, `get_scan`, `list_scan_policies`: Images, Schwachstellen und Richtlinien.
- `list_backup_targets`, `list_backup_policies`, `list_backup_snapshots`: Backups.
- `list_schedules`, `list_notification_channels`, `list_registry_credentials`, `get_updates`, `get_server_tls`.
- `get_approval`, `list_approvals`: Stand von Freigaben, auch welcher Schritt gerade auf dich wartet.

## Ändern (nach Freigabe) {#aendern}

Ändernde Werkzeuge führen über MCP und die API nichts aus. Sie antworten mit der ID einer Freigabe-Anfrage; den Stand liefert `get_approval`. Jeder Schritt hat ein Risiko: niedrig, mittel, hoch oder kritisch.

- **Container und Stacks:** starten, stoppen, entfernen; Stacks anlegen, Compose ändern, deployen, Secrets setzen, mit Git verbinden.
- **Backups:** Ziele (auch SFTP) und Richtlinien anlegen und ändern, Repository initialisieren, sichern, prüfen, wiederherstellen.
- **Images, Netzwerke, Volumes:** laden, scannen, entfernen, aufräumen.
- **Zeitpläne und Jobs, Benachrichtigungen, Registries, Scan-Richtlinien und Ausnahmen.**
- **Hosts:** per Socket (z. B. Podman), Docker-TCP mit TLS oder Agent hinzufügen, Labels und Standort ändern.
- **Server:** HTTPS-Einstellungen, Update-Einstellungen; Server-Update (hohes Risiko).
- **Benutzer und Gruppen:** sperren, Gruppen und Rollen-Zuweisungen pflegen – immer kritisch und nie für das eigene Konto.
- `propose_plan`: mehrere Schritte als einen Plan vorschlagen.

## Schritte für dich (DU) {#du}

Manches darf nur ein Mensch tun: den Fingerprint eines Host-Schlüssels mit der Angabe des Anbieters vergleichen, ein Token oder Passwort eintragen, den Agent-Befehl auf einem Host ausführen. Solche Schritte stehen im Plan mit **DU**. Erreicht die Ausführung einen DU-Schritt, wartet der Plan, bis du ihn erledigt hast, und läuft dann weiter. Mehr dazu unter [Freigaben und Pläne](hb:assistent/freigaben#menschen).

Secrets gibst du dem Assistenten nie im Gespräch: Du trägst sie im DU-Schritt ein. Sie werden verschlüsselt gespeichert und nur dem Schritt übergeben, der sie braucht.

## Was bewusst fehlt {#fehlt}

Terminals, Dateizugriff in Containern und Volumes und das Anzeigen von Secret-Werten gibt es für Assistenten nicht. Ebenso bleiben Anmeldung und zweiter Faktor, Tokens, Dienstkonten, Rollen-Definitionen, Identitätsanbieter, der Not-Aus und die Regeln des Assistenten Menschen vorbehalten – der Assistent hebt seine eigenen Rechte nie an. Freigeben und DU-Schritte erledigen können nur Menschen.
