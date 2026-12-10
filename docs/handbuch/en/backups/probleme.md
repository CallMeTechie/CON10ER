---
title: Troubleshooting
summary: What to do when a backup fails, the host key of an SFTP target changes or the target is full.
order: 60
runtimes: [docker]
related: [backups/ziele, backups/richtlinien, betrieb/benachrichtigungen]
open_in: /backups
open_in_label: Backups
keywords: [error, failed, host key changed, fingerprint, full, locked, lock, wrong password, offline]
updated: 0.2.0
---

You see failed backups on the Backups page and in the dashboard. **View job** opens the log with the exact message.

## Host key has changed {#host-schluessel-geaendert}

If an SFTP target reports a changed host key, every connection stops. CON10ER shows **Host key has changed** on the target.

1. Open the target and click **Compare fingerprint** or **Fetch again**.
2. Compare the new fingerprint with your provider's details.
3. Only accept it if the provider confirms the change, for example after an announced move.

> [!WARNING]
> An unexpectedly changed key can mean that someone poses as your target. Don't accept it then.

## Common messages {#meldungen}

| Message | What helps |
|---|---|
| Host offline | The policy's host isn't connected. The backup is skipped; check the agent. |
| Wrong password | The restic password of the target doesn't match the repository. |
| Repository locked | Another backup is still running or was killed. Wait until it has finished and start again. |
| Target full | Shorten the retention, free space with “prune” or enlarge the target. |
| Before hook failed | The command in the container failed. The log shows its output. |

## Get notified {#benachrichtigung}

Create a rule for the events `backup.failed` and `backup.succeeded` and you learn about it right away, see [Notifications](hb:betrieb/benachrichtigungen).
