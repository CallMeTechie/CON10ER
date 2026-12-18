---
title: Credentials for private repositories
summary: Create a token or an SSH key for private repositories. CON10ER can generate the key pair itself.
order: 20
related: [git/stacks-aus-git, git/zurueckschreiben, tresor/ueberblick, backups/ziele#schluessel]
open_in: /settings/tenant/tresor?art=git
open_in_label: Vault › Git
keywords: [git credentials, deploy key, ssh key, token, https, known_hosts, private, generate key]
updated: 0.5.0
---

Public repositories need no credentials. For private ones you create an entry of the kind **Git access** in the **vault** (up to 0.4 this was “Git credentials”). Values are stored encrypted and never shown again. [Open in CON10ER: Vault](app:/settings/tenant/tresor?art=git)

## HTTPS with token {#https}

Create an access token with read access to the repository at the Git host. In the vault choose **HTTPS with token** under **Sign in with** and enter user name and token. Empty means user `git`; GitLab often expects `oauth2` with tokens.

## SSH key {#ssh}

1. Choose **SSH key** under **Sign in with** and then **Generate a key pair**. CON10ER creates an Ed25519 pair.
2. Copy the public key from the page of the entry.
3. Add it at the Git host as a deploy key, read-only for plain fetching.
4. Optional: add the Git host's host keys (`known_hosts`).

Alternatively, paste an existing private key without a passphrase.

> [!WARNING]
> Without host keys CON10ER accepts any SSH host key. Get them with `ssh-keyscan github.com` and compare them with the provider's documentation.

## Write access for writing back {#schreiben}

If you want to write changes from CON10ER back to the repository, the credential needs write access: a token with write access or a deploy key with “write access”. See [Write changes back](hb:git/zurueckschreiben).

## Permissions {#rechte}

Whoever has `vault:manage` may manage entries in the vault. Assigning credentials to a stack or changing the URL of a stack with credentials still needs `git:manage` globally – that way nobody with permissions for just one host can send a token to a foreign server. See [The vault at a glance](hb:tresor/ueberblick).
