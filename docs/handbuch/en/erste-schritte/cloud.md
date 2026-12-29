---
title: First steps in CON10ER Cloud
summary: From the invitation to the first app – stacks in CON10ER Cloud, your own hosts, addresses, the daily backup, what your plan includes and what happens after you cancel.
order: 50
related: [erste-schritte/erster-stack, hosts/agent, backups/komplettsicherung]
open_in: /
open_in_label: Dashboard
keywords: [cloud, con10er cloud, plan, limit, trial, subscription, cancel, read-only, upgrade, invitation, manage.con10er.com, stacks, backup, restore, address]
questions: Do I need a server of my own?|Why can I not create another stack?|How do I put a stack back to a backup?|What happens to my data after I cancel?
updated: 0.14.1
---

In **CON10ER Cloud** your apps run with us. You do not need a server: you create a **stack**, and we take care of the space, updates of the platform and the daily backup. With Team and Business you can also connect [your own hosts](#server).

## Signing in {#anmelden}

After the order you get an e-mail with the link **Set a password** (valid for 7 days). From then on you sign in with your e-mail address. The short name of your workspace, e.g. `acme`, is only an identifier – you only need it for the [company sign-in](hb:zugriff/firmenanmeldung). Set up a second factor right away under **Settings › Security**.

## The first app {#stack}

A **stack** is an app with everything it needs, for example a blog with its database.

1. On the start page click **Start** next to an app. **View all apps** shows the whole catalog.
2. Check the **address**, for example `fotos-acme.con10er.cloud`. Next to it you see whether it is free; if it is taken, CON10ER suggests another one. With **Own domain …** you use your own.
3. Click **Start now**. HTTPS and the daily backup are already on.

4. After that you see the **overview** of your stack. While the app is starting, it says **Still starting …**. As soon as the app answers at its address, the button **Open app** appears. You open the Compose file only if you want to: with **Edit file**.

There is nothing else to set. CON10ER creates passwords itself; name, time zone and more are under **More settings**.

If you have a Compose file of your own, click **Paste a Compose file** or **Start from Git**. Some apps need access to the host and therefore do not run in CON10ER Cloud. CON10ER tells you before the start.

CON10ER may refuse a **domain of your own** because another workspace uses a domain above or below it. Contact support then: we allow it for you if it is yours.

### Setting up your account in the app {#ersteinrichtung}

Some apps ask for a new main account when they are opened for the first time, for example Gitea, WordPress, Uptime Kuma, Immich, n8n and Audiobookshelf. Others start with a password that anybody can look up, for example BookStack, Joplin and Mealie. Whoever finds the address first could take over the app. That is why their address is **behind the CON10ER sign-in from the start**.

1. Click **Open app** on the start page or in the overview of the stack and sign in with your CON10ER account.
2. Create your account in the app or change the password. CON10ER shows you the known login if there is one.
3. Then decide in CON10ER:
   - **Setup done, open for everyone**: everybody reaches the address, and only the sign-in of the app applies. Apps on your phone and other visitors get through only now.
   - **Keep protected**: the CON10ER sign-in stays in front of the app. You can still open the address later.

The protection stays after a restart, with another domain and after a suspension. If you delete the data of a stack or reset it to a backup older than your setup, CON10ER protects the address again. Only users who may change domains can open it; the audit log records it.

> [!NOTE]
> CON10ER recognises only apps from the catalog. If you start an app with your own Compose file or from Git, switch the sign-in on yourself under **Domains › Route login** before you set it up.

### Apps without a sign-in of their own {#anmeldung-davor}

Node-RED, Prometheus, Loki, Homepage and Stirling-PDF do not ask for a password themselves. CON10ER therefore puts its own sign-in in front: you open the address and sign in with your CON10ER account, including the second factor. All other users of your workspace can do that too.

If somebody without a CON10ER account needs access, create a [route user](hb:domains/routen-login#benutzer) with a password of their own under **Domains › Route login**. There you also switch the sign-in off – the app is then open to everybody.

### Your stacks {#stackliste}

Under **Stacks** you see address, status and last backup. **Open** takes you to the app, the menu **…** to putting it back and deleting it. Your plan and the backup are below.

Which apps run on your own hosts only is listed under [Apps in CON10ER Cloud](hb:app-vorlagen/katalog#cloud).

### What is different in CON10ER Cloud {#unterschiede}

- **An address instead of a port:** published ports (`ports:`) become internal ports. From outside you reach your app through its domain.
- **Volumes instead of folders:** named volumes work as usual, your own folders on the host are not available.
- **Ready-made images:** `build` does not work. Use an image from a registry.
- **No access to the host:** `privileged`, devices, the host network, the Docker socket and similar settings are blocked.

If your Compose file contains any of this, CON10ER lists every place at once before anything starts. Vulnerability scans, your own backup policies and the host view exist only for your own hosts.

## Daily backup {#sicherung}

Every night we back up the volumes of every stack and keep the backups for **7 days**. CON10ER pauses the stack for a moment so that the data fit together. If backups fail for a longer time, the last successful one is kept as long as the stack exists.

With **Reset a stack …** you choose a stack and a backup. CON10ER first backs up the current state, then restores the data and starts the stack again. This restores the data in the volumes, not the Compose file; the revisions of the stack are there for that. If there is not enough free storage right now, CON10ER tells you and changes nothing. Try again later then.

If you delete a stack, its backups are kept until their time is up, but you can no longer get at them yourself. Download everything first if you still need it.

**Download everything** creates a [full backup](hb:backups/komplettsicherung) with all stacks and their data.

## Connecting your own hosts {#server}

With **Team** and **Business** you connect as many hosts of your own as you like, for example a NAS in the office. Stacks on them count just like stacks in CON10ER Cloud.

1. Open **Hosts › Connect a host** and copy the command. For Podman or a Compose file switch above the command.
2. Run it on a Linux server with Docker 24 or newer (x86_64 or arm64).
3. Wait a moment: the host shows up by itself, usually after 10 to 20 seconds.

The agent opens the connection **outbound** through port 443. You do not have to open a port, and a firewall only has to allow outgoing HTTPS. The token in the command is valid for 24 hours and works once; **New token** creates a new command and makes the old one invalid. Direct connections through Docker TCP, a socket or the Kubernetes API are not available.

When you start an app you then choose whether it runs in CON10ER Cloud or on a host of your own. You back up your own hosts yourself with [backup policies](hb:backups/richtlinien).

## Inviting your team {#team}

Enter the e-mail address and a role. The person gets a link and sets their password themselves. An address can have only one account in CON10ER Cloud.

## AI assistant {#assistent}

The [AI assistant](hb:assistent/ueberblick) knows the rules of CON10ER Cloud. Once it is set up, one sentence such as “Install Vikunja” is enough: it creates the stack in CON10ER Cloud, the address comes by itself, and it checks whether the app answers.

- It works only in your workspace and with your permissions.
- Your plan applies to it. When all stacks are taken, it says so at once and does not create a plan for approval.
- It asks you before it deletes anything, also at the level **Independent**.
- It has tools for hosts, backup targets, Swarm and Kubernetes only if your plan includes own hosts.

## Your plan {#plan}

| Plan | Stacks | Users | Also |
|---|---|---|---|
| **Start** | 3 | 3 | – |
| **Team** | 10 | 10 | your own hosts, sign-in through SSO, four-eyes approvals, alerts with escalation |
| **Business** | 30 | unlimited | everything in Team, export of the audit log, priority support |

- Every **stack** counts, a stopped one too. How many containers it has does not matter.
- Your own hosts do not count, only the stacks on them.
- **Users** are people; service accounts do not count.

Every stack may use a normal amount of resources. You only get a notice if one keeps hitting an upper limit.

### Disk space used up {#speicherplatz}

If your volumes and images take too much space, your apps keep running, but CON10ER pulls no new images and accepts no deployments and new stacks. Delete data, volumes or stacks you no longer need. Deleting a stack keeps its volumes unless you select them too. After a few minutes you can go on.

In Team and Business you set up the [company sign-in through SSO](hb:zugriff/firmenanmeldung) yourself.

You manage your plan in the shop under **Manage the plan in the shop**.

## When a limit is reached {#limit}

A limit never switches anything off: everything you have keeps running. Only another stack or another account is refused. CON10ER then shows what is in use and which plan fits; **Switch to Team** opens your subscription. The new plan applies at once.

If you do not want to change the plan, delete a stack or an account you no longer need.

## Payment due and suspension {#zahlung}

While a payment is outstanding, a note appears at the top of every page. Everything keeps working. If it stays outstanding, the workspace is **suspended**: sign-in and API tokens stop working, and your stacks in CON10ER Cloud stop. Their data stays. As soon as the payment arrives they start again by themselves. Containers on your own hosts always keep running.

## After you cancel {#kuendigung}

After the end of the term **your stacks in CON10ER Cloud stop** and can no longer be reached; visitors see a neutral page. Volumes and backups stay. CON10ER does not touch containers on your own hosts.

The workspace is then **read-only for 30 days**. You can sign in, look at everything, change your password, and create and download a **full backup** including the data of the volumes. CON10ER refuses changes. The deletion date and **Download everything** are at the top of every page.

If you want to stay, choose **Reactivate** in the customer area of the shop during this time. When your subscription runs again, the stacks that CON10ER stopped start by themselves after a short while. What you had stopped yourself before stays stopped.

All administrators and the contract partner get an e-mail 7 days and 1 day before the deletion. On that day CON10ER removes the workspace with all data: your **stacks in CON10ER Cloud with their volumes and daily backups** and your full backups, **including those on your backup targets**. So download the file before and keep it somewhere else. While the workspace is read-only, you can also check under **Backups** whether the file can be read. The snapshots of your backup policies on your own targets stay, and so do the containers on your own hosts.

## Moving to your own installation {#wechsel}

The [full backup](hb:backups/komplettsicherung) moves you in both directions: download the file, import it in the other installation and connect your own hosts again. Towards CON10ER Cloud you choose **CON10ER Cloud** as the target of the stacks. Stacks and users in the file count against your plan. CON10ER leaves out what CON10ER Cloud does not offer and tells you before. Data of volumes only come along if they are in the file.
