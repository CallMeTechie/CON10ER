---
title: First steps in CON10ER Cloud
summary: From the invitation to the first app – connecting a server, inviting your team, what your plan includes and what happens when a limit is reached or after you cancel.
order: 50
related: [erste-schritte/erster-stack, hosts/agent, backups/komplettsicherung]
open_in: /
open_in_label: Dashboard
keywords: [cloud, con10er cloud, plan, limit, trial, subscription, cancel, read-only, upgrade, invitation, manage.con10er.com]
questions: How do I connect my first server?|Why can I not connect another host?|What happens to my data after I cancel?
updated: 0.11.0
---

In **CON10ER Cloud** we run the CON10ER server for you. Your containers keep running on **your own servers**; CON10ER Cloud only stores the management data: stacks, users, vault, schedules and the audit log.

## Signing in {#anmelden}

After the order you get an e-mail with the link **Set a password** (valid for 7 days). From then on you sign in with your e-mail address. The short name of your workspace, e.g. `acme`, is only an identifier – you only need it for the [company sign-in](hb:zugriff/firmenanmeldung). Set up a second factor right away under **Settings › Security**.

## Connecting the first server {#server}

At the first sign-in the dashboard shows the **first steps** with a ready-made command.

1. Open a terminal on a Linux server with Docker 24 or newer (x86_64 or arm64).
2. Copy the command and run it there. For Podman or a Compose file switch above the command.
3. Wait a moment: the server shows up by itself, usually after 10 to 20 seconds.

The agent opens the connection **outbound** through port 443. You do not have to open a port, and a firewall only has to allow outgoing HTTPS. The token in the command is valid for 24 hours and works once; **New token** creates a new command and makes the old one invalid.

Connect more servers under **Hosts › Add host**, always through the agent. Direct connections through Docker TCP, a socket or the Kubernetes API are not available in CON10ER Cloud.

**Go to the dashboard** leaves the first steps; the button **First steps** on the dashboard takes you back until everything is done.

## Inviting your team {#team}

Enter the e-mail address and a role. The person gets a link and sets their password themselves. An address can have only one account on the server.

## Your plan {#plan}

| Plan | Hosts | Users | Also |
|---|---|---|---|
| **Start** | 3 | 3 | – |
| **Team** | 10 | 10 | sign-in through SSO, four-eyes approvals, alerts with escalation |
| **Business** | 30 | unlimited | everything in Team, export of the audit log, priority support |

- **Containers** are not counted.
- A **host** counts as soon as its agent has registered.
- **Users** are people; service accounts do not count.

In Team and Business you set up the [company sign-in through SSO](hb:zugriff/firmenanmeldung) yourself.

You manage your plan in the shop under **Manage the plan in the shop**.

## When a limit is reached {#limit}

A limit never switches anything off: everything you have keeps running. Only another host or another account is refused. CON10ER then shows what is in use and which plan fits; **Upgrade in the shop** opens your subscription. The new plan applies at once. If you already ran the agent command and it was turned away, the same command works after the upgrade as long as the token is valid.

If you do not want to change the plan, remove a host or an account you no longer need.

## Payment due and suspension {#zahlung}

While a payment is outstanding, a note appears at the top of every page. Everything keeps working. If it stays outstanding, the workspace is **suspended**: sign-in and API tokens stop working. Your containers keep running.

## After you cancel {#kuendigung}

After the end of the term the workspace is **read-only for 30 days**. You can sign in, look at everything, change your password, and create and download a **full backup**. CON10ER refuses changes and jobs on your servers.

All administrators get an e-mail 7 days and 1 day before the deletion. On that day CON10ER removes the workspace with all data and its full backups, **including those on your backup targets**. So download the file before and keep it somewhere else. The snapshots of your backup policies on your own targets stay, and so do your containers.

## Moving to your own installation {#wechsel}

The [full backup](hb:backups/komplettsicherung) moves you in both directions: download the file, import it in the other installation and connect the agents again. When you import into CON10ER Cloud, the users in the file count against your plan.
