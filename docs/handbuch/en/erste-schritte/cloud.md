---
title: First steps in CON10ER Cloud
summary: From the invitation to the first app – stacks in CON10ER Cloud, your own servers, addresses, the daily backup, what your plan includes and what happens after you cancel.
order: 50
related: [erste-schritte/erster-stack, hosts/agent, backups/komplettsicherung]
open_in: /
open_in_label: Dashboard
keywords: [cloud, con10er cloud, plan, limit, trial, subscription, cancel, read-only, upgrade, invitation, manage.con10er.com, stacks, backup, restore, address]
questions: Do I need a server of my own?|Why can I not create another stack?|How do I put a stack back to a backup?|What happens to my data after I cancel?
updated: 0.11.0
---

In **CON10ER Cloud** your apps run with us. You do not need a server: you create a **stack**, and we take care of the space, updates of the platform and the daily backup. With Team and Business you can also connect [your own servers](#server).

## Signing in {#anmelden}

After the order you get an e-mail with the link **Set a password** (valid for 7 days). From then on you sign in with your e-mail address. The short name of your workspace, e.g. `acme`, is only an identifier – you only need it for the [company sign-in](hb:zugriff/firmenanmeldung). Set up a second factor right away under **Settings › Security**.

## The first app {#stack}

A **stack** is an app with everything it needs, for example a blog with its database.

1. Choose an app from the catalog or create a stack with a Compose file of your own.
2. Take **CON10ER Cloud** as the target.
3. Deploy the stack.

Your app then has an address of its own with `https`, for example `blog-acme.con10er.cloud`. You set up a domain of your own on the stack under **Domain**. If CON10ER refuses it because another workspace uses a domain above or below it, contact support: we allow it for you if it is yours.

Which apps run on your own hosts only is listed under [Apps in CON10ER Cloud](hb:app-vorlagen/katalog#cloud).

### What is different in CON10ER Cloud {#unterschiede}

- **An address instead of a port:** published ports (`ports:`) become internal ports. From outside you reach your app through its domain.
- **Volumes instead of folders:** named volumes work as usual, folders of the server are not available.
- **Ready-made images:** `build` does not work. Use an image from a registry.
- **No access to the server:** `privileged`, devices, the host network, the Docker socket and similar settings are blocked.

If your Compose file contains any of this, CON10ER lists every place at once before anything starts. Vulnerability scans, your own backup policies and the host view exist only for your own servers.

## Daily backup {#sicherung}

Every night we back up the volumes of every stack and keep the backups for **7 days**. CON10ER pauses the stack for a moment so that the data fit together.

To **put a stack back** you choose a backup. CON10ER first backs up the current state, then restores the data and starts the stack again. This restores the data in the volumes, not the Compose file; the revisions of the stack are there for that.

If you delete a stack, its backups are kept until their time is up, but you can no longer get at them yourself. Download a [full backup](hb:backups/komplettsicherung) with data first if you still need them.

## Connecting your own servers {#server}

With **Team** and **Business** you connect as many servers of your own as you like. Stacks on them count just like stacks in CON10ER Cloud.

1. Open **Hosts › Add host** and copy the command. For Podman or a Compose file switch above the command.
2. Run it on a Linux server with Docker 24 or newer (x86_64 or arm64).
3. Wait a moment: the server shows up by itself, usually after 10 to 20 seconds.

The agent opens the connection **outbound** through port 443. You do not have to open a port, and a firewall only has to allow outgoing HTTPS. The token in the command is valid for 24 hours and works once; **New token** creates a new command and makes the old one invalid. Direct connections through Docker TCP, a socket or the Kubernetes API are not available.

You back up your own servers yourself with [backup policies](hb:backups/richtlinien).

## Inviting your team {#team}

Enter the e-mail address and a role. The person gets a link and sets their password themselves. An address can have only one account on the server.

## Your plan {#plan}

| Plan | Stacks | Users | Also |
|---|---|---|---|
| **Start** | 3 | 3 | – |
| **Team** | 10 | 10 | your own servers, sign-in through SSO, four-eyes approvals, alerts with escalation |
| **Business** | 30 | unlimited | everything in Team, export of the audit log, priority support |

- Every **stack** counts, a stopped one too. How many containers it has does not matter.
- Your own servers do not count, only the stacks on them.
- **Users** are people; service accounts do not count.

Every stack may use a normal amount of resources. You only get a notice if one keeps hitting an upper limit.

### Disk space used up {#speicherplatz}

If your volumes and images take too much space, your apps keep running, but CON10ER pulls no new images and accepts no deployments and new stacks. Delete data, volumes or stacks you no longer need. Deleting a stack keeps its volumes unless you select them too. After a few minutes you can go on.

In Team and Business you set up the [company sign-in through SSO](hb:zugriff/firmenanmeldung) yourself.

You manage your plan in the shop under **Manage the plan in the shop**.

## When a limit is reached {#limit}

A limit never switches anything off: everything you have keeps running. Only another stack or another account is refused. CON10ER then shows what is in use and which plan fits; **Upgrade in the shop** opens your subscription. The new plan applies at once.

If you do not want to change the plan, delete a stack or an account you no longer need.

## Payment due and suspension {#zahlung}

While a payment is outstanding, a note appears at the top of every page. Everything keeps working. If it stays outstanding, the workspace is **suspended**: sign-in and API tokens stop working, and your stacks in CON10ER Cloud stop. Their data stays. As soon as the payment arrives they start again by themselves. Containers on your own servers always keep running.

## After you cancel {#kuendigung}

After the end of the term **your stacks in CON10ER Cloud stop** and can no longer be reached; visitors see a neutral page. Volumes and backups stay. CON10ER does not touch containers on your own servers.

The workspace is then **read-only for 30 days**. You can sign in, look at everything, change your password, and create and download a **full backup** including the data of the volumes. CON10ER refuses changes.

If you want to stay, choose **Reactivate** in the customer area of the shop during this time. When your subscription runs again, the stacks that CON10ER stopped start by themselves after a short while. What you had stopped yourself before stays stopped.

All administrators get an e-mail 7 days and 1 day before the deletion. On that day CON10ER removes the workspace with all data: your **stacks in CON10ER Cloud with their volumes and daily backups** and your full backups, **including those on your backup targets**. So download the file before and keep it somewhere else. The snapshots of your backup policies on your own targets stay, and so do the containers on your own servers.

## Moving to your own installation {#wechsel}

The [full backup](hb:backups/komplettsicherung) moves you in both directions: download the file, import it in the other installation and connect your own servers again. Towards CON10ER Cloud you choose **CON10ER Cloud** as the target of the stacks. Stacks and users in the file count against your plan. CON10ER leaves out what CON10ER Cloud does not offer and tells you before. Data of volumes only come along if they are in the file.
