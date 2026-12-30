---
title: Cloud customers and the shop connection
summary: CON10ER Cloud on your server – connecting the shop with one click, renewing its token, changing limits, suspending customers and what a deletion removes.
order: 110
related: [mandanten/ueberblick, mandanten/ansicht-uebernehmen, zugriff/audit-log, betrieb/konfiguration]
open_in: /settings/server/cloud
open_in_label: Cloud customers
keywords: [cloud, cloud customers, shop, connect the shop, CON10ER_CLOUD, CON10ER_CLOUD_TOKEN, "cloud:manage", limits, suspend, trial, deletion, cloud hosts, upper limits, app domain, backup]
questions: How do I connect the shop to CON10ER?|How do I renew the shop's token without an outage?|How do I change the limit of a customer?|What is removed when a customer is deleted?
updated: 0.15.1
---

With **CON10ER Cloud** a shop sells workspaces on your server. Every customer is a **tenant** of its own that the shop creates through the cloud API after the order. You find them all under **Settings › Server › Cloud customers**.

## Switching it on {#einschalten}

Set `CON10ER_CLOUD=on` in the `.env` next to `compose.yaml` and restart CON10ER there with `docker compose up -d`. If you installed CON10ER before version 0.15.1, run the installation script once with `--update` first, because older `compose.yaml` files do not pass the switch on. Without the switch the page is missing and the API answers 404. You also need:

- **e-mail delivery** (Settings › Server › E-mail delivery) – without it no invitations go out and orders are refused,
- a licence that allows enough **tenants**,
- at least one [cloud host](#cloud-hosts), otherwise customers cannot create stacks.

If you switch CON10ER Cloud off again later, limits and suspensions of existing customers stay in force. Only the API, reminders and deletions pause.

## Cloud hosts {#cloud-hosts}

The stacks of your customers run on **cloud hosts**: Linux hosts of yours that you connect through the agent as usual and then add to CON10ER Cloud. You manage them under **Settings › Server › Cloud hosts**: there you see stacks, customers and load per host and set the upper limits. Customers never see on which host something runs, nor how busy it is.

- **Setting up a new server:** **Set up a new cloud host** shows you a command for an empty Linux server, ideally with Debian or Ubuntu. Run it there as root. It installs Docker and gVisor, sets the firewall for containers and connects the server. It first shows what it will change and asks you (its output is in German). After that CON10ER checks the server and you add it. If the command stops, it names the reason, for example other containers on the server; nothing has been changed then.
- **Preparing by hand:** customers have to be separated from the host (gVisor or `userns-remap`), and a firewall has to block the way into your internal network. CON10ER checks this as far as it can when you add the host. The full guide is in `docs/cloud-hosts.md` (German).
- **Add an existing host:** click the button and choose the host. The check tells you what is missing; you can add it only once the check passes. Notes do not hold you back, for example when IPv6 is missing (BookStack and Paperless-ngx do not start then) or no time server can be reached (Joplin).
- **Places:** every host takes at most as many stacks as you set (50 by default). New stacks go to the host with the smallest share of places in use. If all are full or offline, customers read that there is no place right now, and you get a notice.
- **Take nothing new:** takes a host out of the distribution. Existing stacks stay there.
- **Emptying:** moves all stacks to other hosts, see [Moving stacks](#umziehen).
- **Removing:** works only when no stacks, no data of customers and no pending removal are left on the host.

Only platform administrators change cloud hosts and their settings, not the shop.

## Moving stacks {#umziehen}

In the menu **…** of a cloud host you move stacks to another host. At most the customer notices “Under maintenance, back in a moment”. They never see the host.

- **Move a stack …:** a single stack. CON10ER chooses the host with the most room, or you name one. If stacks of a customer share data or networks, they move together.
- **Empty the host …:** all stacks one after the other, for example before maintenance. You see the progress, can cancel, and at the end get a list of what did not work and why. After that the host can be removed.
- **Host lost …:** the host does not answer any more. CON10ER rebuilds the stacks on other hosts from their last backup. Before that it shows you how old each backup is and which stacks have none.

A stack only stands still while CON10ER transfers and compares its data. If something does not work it goes on in its old place. Stopped stacks of suspended or cancelled customers stay stopped.

If a lost host comes back, the stacks that moved do not start there again. Their old data stays, because it may be newer than the backup. On the page **Cloud hosts** you decide when CON10ER deletes it.

> [!ACHTUNG]
> Only choose **Host lost …** when the host has really failed. Everything after the last backup is missing afterwards.

## Upper limits, addresses and backup {#obergrenzen}

- **Upper limits** apply to every stack of all customers: memory, CPU and processes per container, containers per stack and disk space. CON10ER measures every hour. When a stack hits a limit, the customer gets a notice without figures, and you see the measured values. New values apply to a container once its stack is deployed again. The default of 3072 MB per container is enough for every app in the catalog; the limits together may exceed the memory of the host. `docs/cloud-hosts.md` explains what to watch then.
- **Disk space per customer** (default 50 GB): counts volumes, containers and pulled images on all cloud hosts. Above it CON10ER refuses new images, deployments and stacks until the customer has made room. What runs keeps running. A host that is nearly full gets no new stacks, and you are warned. If a host cannot be measured several times in a row, CON10ER tells you; until then the last values apply.
- **Domains:** if a customer or you yourself use a domain, no other customer gets one below or above it. You enter exceptions in the settings of the cloud hosts under **Allowed domains**. No customer gets wildcards or DNS zones directly on a public suffix such as `co.uk`, not even with an exception.
- **App domain:** new stacks get an address such as `blog-acme.con10er.cloud`. You need a DNS record `*.<app domain>` pointing to CON10ER Edge and a wildcard certificate. **Settings › Server › Cloud hosts › Settings** shows whether both are in place, and you set them up with **Set up** or **Set via API**. The easiest way is [the API of your provider](hb:domains/wildcard-zertifikate#anbieter-api). Customers see nothing of this. No customer can take over the address of another.
- **Backup target:** CON10ER backs up the volumes of all stacks every night and keeps them for 7 days. The newest successful backup of a stack stays after that too, as long as the stack exists. Every customer has a repository of their own there, with a password of its own. Only your CON10ER server has to reach the target (S3, SFTP or REST); its credentials never go to a cloud host. Without a target there is no backup.

## Connecting the shop {#shop-verbinden}

1. Open **Cloud customers** and choose the stack of the shop under **Shop connection**. CON10ER suggests `con10er-shop`.
2. Click **Connect the shop** and confirm with your second factor (without one with your password).
3. Click **Deploy now**. Only then does the shop know the token.

CON10ER creates the service account `shop` for this. Its role `cloud-shop` holds only `cloud:manage`: it can manage cloud tenants and nothing else. CON10ER writes the token straight into the secret `CON10ER_CLOUD_TOKEN` of the stack. You never see it, and it is neither in the audit log nor in the server logs.

The Compose file of the shop has to pass the secret on, otherwise the page points it out:

```yaml
services:
  shop:
    environment:
      CON10ER_CLOUD_TOKEN: ${CON10ER_CLOUD_TOKEN}
```

Only a **platform administrator in their sign-in session** can connect, renew and disconnect – neither an API token nor the AI assistant.

> [!NOTE]
> If an account `shop` or a role `cloud-shop` with other permissions exists already, CON10ER changes nothing and stops. Rename or delete it, then connect the shop again.

### Renewing the token {#token-erneuern}

**Renew the token** first writes a new token into the secret. The previous one stays valid until the shop uses the new one for the first time, at most 24 hours. Deploy the shop within that time and it does not notice the change. If you suspect that a token got into the wrong hands, use **Disconnect** and connect again: that ends every token at once.

### Disconnecting {#trennen}

**Disconnect** revokes the token at once and removes service account and secret. A secret you changed yourself stays. Until you connect the shop again it cannot create or change workspaces. Existing customers keep working.

## The list {#liste}

| Status | Meaning |
|---|---|
| **Trial** | runs until the given date; if the shop is silent for 3 days after it you get a notice in the inbox |
| **active** | paid subscription |
| **payment due** | the shop reported a failed payment, the customer keeps working |
| **suspended** | no sign-in, API tokens of the tenant have no effect, stacks on cloud hosts are stopped |
| **cancelled** | read-only until the given date, then deletion; stacks on cloud hosts are stopped |

**Open** is [taking over the view](hb:mandanten/ansicht-uebernehmen) with a reason and an entry in the customer's audit log.

## Changing limits {#limits}

**Change limits …** overrides stacks and users of the plan, e.g. as a goodwill gesture. The reason goes into the audit log. Your own limits stay when the plan changes; **Back to the plan** ends them. Features such as SSO or four-eyes approvals always follow the plan.

## Company sign-in of customers {#sso}

Administrators with the Team or Business plan set up their OIDC provider themselves, see [company sign-in](hb:zugriff/firmenanmeldung). Your server fetches the addresses of these providers, but only through `https` and only at public addresses; `CON10ER_IDP_ALLOW_PRIVATE` and `CON10ER_IDP_ALLOW_HOSTS` do not apply to them. Under **Settings › Server › Sign-in (SSO)** you only see your own, server-wide providers; these appear on the sign-in page as before.

Deleting a tenant removes its providers and links. The full backup of the server contains them, the full backup of a tenant does not: after a move the customer sets up the provider again.

## Suspending {#sperren}

**Suspend …** signs everyone in the tenant out and prevents new sign-ins. Open terminals end, new jobs on its hosts are refused. **Lift the suspension** restores the state that fits the subscription. The shop may change the state again with the next subscription event.

In the states **suspended** and **cancelled** CON10ER stops all containers of the customer on your cloud hosts:

- Volumes and backups stay, the daily backup continues.
- The addresses answer with a neutral page that says the site is unavailable, without a reason.
- A restart of the host does not start the containers either. For this CON10ER sets their restart policy to `no` in the meantime.
- If a host has no connection, CON10ER stops or starts the containers as soon as it is back.
- Containers on the customer's own hosts keep running.

When the customer is active again, exactly the containers that CON10ER stopped start, with their old restart policy. What the customer had stopped before stays stopped. If stopping or starting fails several times you get a notice in the inbox.

## Deletion {#loeschung}

A cancelled customer is deleted automatically on the deletion date. Its administrators and the contract partner named by the shop get an e-mail 7 days and 1 day before, saying that they can **reactivate** the subscription in the customer area of the shop until then. If both have the same address, only one e-mail is sent. The shop no longer writes about this itself. CON10ER checks once an hour.

**Nothing is deleted without notice:** CON10ER deletes only when the mail server has accepted the notice for each of these addresses and the date named in it has come. If sending fails, CON10ER tries again every hour. If it has become too late for the notice (less than 1 day), the deletion moves to 7 days after the e-mail. When a deletion is waiting you get a notice in the inbox. Then check the outgoing e-mail and the addresses.

On the cloud hosts CON10ER removes all containers, volumes and networks of the customer and then its daily backups. If a host or the backup target cannot be reached right now, CON10ER catches up as soon as it can. Until then the removal is listed in the overview of the cloud hosts.

Also removed are hosts, stacks, users, vault, schedules, domains and everything else that belongs to the tenant, plus terminal recordings and its **full backups** – on the server and on its backup targets. If CON10ER cannot reach a backup target, it deletes the tenant anyway and names the files left behind in the entry `cloud.tenant.delete` of your audit log.

What stays:

- the **audit log**, because its entries are chained by checksums. It still holds names, e-mail and IP addresses of the customer's people. Changing single entries would break the chain.
- a record with identifier, subscription number, plan and times, so the shop can follow what happened. CON10ER replaces company name and short name with `deleted-` and the start of the identifier,
- sometimes an **empty folder** on the backup target of your cloud hosts: CON10ER removes it on S3 and SFTP (with an SSH key); on a REST server it stays, and with Backblaze B2 leftovers are possible,
- your own **server backups** until their retention ends. They contain the customer's data as well.
- snapshots the customer wrote to their own targets with their own backup policies.

> [!WARNING]
> How long you may or must keep these data depends on your contracts and on data protection law. Settle that before you sell CON10ER Cloud.
