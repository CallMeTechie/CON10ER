---
title: Hardening
summary: The most important points to run CON10ER securely – network, accounts, secrets and monitoring.
order: 90
related: [betrieb/reverse-proxy, zugriff/zwei-faktor, betrieb/sicherung]
keywords: [hardening, security, checklist, secure, best practice]
updated: 0.2.0
---

CON10ER controls Docker and thereby has root rights on your hosts. This list helps you to secure it well.

## Network {#netz}

- CON10ER runs behind a reverse proxy with HTTPS; port 8080 is reachable for the proxy only.
- The interface isn't public without need: better through a VPN or with an IP allow list at the proxy.
- Until the first administrator exists, the server isn't publicly reachable.

## Accounts {#konten}

- Every administrator has a second factor; the server-wide 2FA requirement is on.
- A local administrator account stays as emergency access.
- Roles follow least privilege; tokens have an expiry date.

## Hosts and agents {#hosts}

- Agents with `CON10ER_AGENT_DENY_PRIVILEGED=true` where no privileged containers are needed.
- The host terminal only where it is really needed.
- The Docker socket isn't exposed unprotected over TCP anywhere.

## Secrets and operations {#betrieb}

- Keep `secret.key` apart from the database backups.
- Secrets instead of plain text in Compose files.
- Notifications for `auth.lockout`, `agent.disconnected`, `backup.failed` and `job.failed`.
- Install updates promptly and practise a restore once.

The detailed checklist is in [docs/haertung.md](https://github.com/CallMeTechie/CON10ER/blob/main/docs/haertung.md).
