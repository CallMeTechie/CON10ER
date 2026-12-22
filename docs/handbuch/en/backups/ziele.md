---
title: Backup targets
summary: Targets are restic repositories: a directory on the host, S3, Backblaze B2, a restic REST server or an SFTP server such as the Hetzner Storage Box.
order: 20
runtimes: [docker]
related: [backups/richtlinien, backups/probleme, backups/con10er-datenbank, glossar/begriffe#sftp]
open_in: /backups?tab=repositories
open_in_label: Backups › Repositories
keywords: [target, backup target, repository, sftp, storage box, storage-box, hetzner, s3, b2, backblaze, rest server, ssh key, known_hosts, fingerprint]
updated: 0.2.0
questions: How do I set up a Hetzner Storage Box as a target? | What if I lose the restic password?
---

A **target** is a restic repository your policies back up to. You create it once and use it for any number of policies.

## Kinds of targets {#arten}

| Kind | For | What you need |
|---|---|---|
| Directory on the host | quick local copy, e.g. on a second disk | path on the host |
| SFTP | storage box, NAS or another server over SSH | host, port, user, path, SSH key |
| S3 compatible | AWS, MinIO, Wasabi and others | endpoint, bucket, access keys |
| Backblaze B2 | low-cost cloud storage | account ID and application key |
| restic REST server | your own restic server | URL, optional password |

A directory target is bound to one host. Every host with a network connection can reach the other targets.

## Set up an SFTP target {#sftp}

1. Open **Backups**, tab **Repositories**, and click **Add target**.
2. Choose the kind **SFTP** and enter host, port, user and the **Path on the target**. Hetzner Storage Boxes use port `23`.
3. For the SSH key choose **Generate key** and add the public part on the target.
4. For the host key click **Fetch**, compare the fingerprint and confirm it.
5. Generate a **restic password**, click **Test connection** and then **Create and initialize**.

[Open in CON10ER: Backups › Repositories](app:/backups?tab=repositories)

## SSH key {#schluessel}

For an SFTP target CON10ER generates its own SSH key (ed25519). The private part stays encrypted in CON10ER. You add the public part to `authorized_keys` on the target, for a storage box for example in the Hetzner console or with `ssh-copy-id`.

Alternatively paste an existing private key in OpenSSH format, optionally with a passphrase. The passphrase is only used to decrypt it when saving and isn't stored.

## Check the host key {#host-schluessel}

So that no foreign server can pose as your target, CON10ER remembers the target's host key (`known_hosts`).

1. Click **Fetch**. CON10ER asks for the key through one of your hosts.
2. Compare the **fingerprint** with your provider's details before you accept it.
3. Tick that it matches. Only then does CON10ER connect.

> [!WARNING]
> If the host key changes later, every connection stops. That is on purpose. What to do then is described under [Host key has changed](hb:backups/probleme#host-schluessel-geaendert).

## The restic password {#passwort}

The password encrypts all data in the target. **Generate** gives you a secure password. CON10ER stores it encrypted and never shows it again.

> [!WARNING]
> Without this password the backups can't be read. Keep it outside CON10ER as well, for example in your password manager. If the server fails, you need it for the restore.

## Usage {#belegung}

Under **Targets and usage** you see how full every target is. For targets without their own size, such as an S3 bucket, you can enter a quota in GB. The Backups page highlights targets above 80 %.

## Targets and tenants {#mandanten}

A host only backs up to targets of its own tenant, because the host receives the credentials of the target. For hosts of another tenant, create a target of its own there.

## Network {#netz}

S3 and REST targets in private networks (such as MinIO at home) are blocked, unless you set `CON10ER_BACKUP_ALLOW_PRIVATE=true` or add an entry to `CON10ER_BACKUP_ALLOW_HOSTS`.
