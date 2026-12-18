---
title: The vault at a glance
summary: All credentials of a tenant in one place – tokens, passwords, SSH keys, Git and registry logins. Values are write-only and nobody can read them.
order: 10
related: [tresor/ki-github, tresor/erneuern, stacks/secrets-und-variablen#tresor, git/zugangsdaten, schwachstellen/registries]
open_in: /settings/tenant/tresor
open_in_label: Vault
keywords: [vault, tresor, credentials, keystore, token, api key, password, ssh key, write-only, allowed targets, ai use, mcp]
updated: 0.5.0
---

The **vault** (Tresor) collects the credentials of your tenant: API keys, passwords, SSH keys, Git and registry logins. Stacks, Git sources and image pulls only refer to an entry. CON10ER puts in the value on the server. [Open in CON10ER: Vault](app:/settings/tenant/tresor)

## Values are write-only {#nur-schreibbar}

You enter a value once. After that CON10ER never shows it again – not to administrators, not through the API. You can only **replace** it. It is stored encrypted with CON10ER's main key; the audit log and the usage log never contain the value, only who used it for what.

## Kinds of entries {#arten}

| Kind | Value | Public parts |
| --- | --- | --- |
| Token / API key | the token | – |
| User + password | the password | user name |
| SSH key | the private key | public key, host keys |
| Registry login | token or password | registry host, user, CA, use for pulls and scans |
| Git access | token (HTTPS) or private key (SSH) | user name, public key, host keys |
| Other secret | any value | – |

You choose the kind when you create the entry; it cannot be changed later.

## Add an entry {#anlegen}

1. Open **Settings › Tenant › Vault** and click **Add entry**.
2. Enter a **name**, choose the **kind** and describe the **purpose** – the assistant sees it too.
3. Enter the **value**. For SSH, CON10ER can generate a key pair for you.
4. Optional: **Expires on** and **Remind** (see [Renewing and expiry](hb:tresor/erneuern#ablauf)).
5. Set the **allowed targets** and the **use by AI**, then **Save entry**.

## Allowed targets {#ziele}

Targets are hosts or host:port, e.g. `api.github.com` or `git.example.com:22`; `*.example.com` allows every subdomain. A target without port applies to every port. CON10ER only sends the value to these addresses when **the assistant or MCP** uses it – any other address is blocked and noted in the usage log.

> [!HINWEIS]
> In **stacks** a value arrives as an environment variable in the container. From there CON10ER cannot control where it goes – the targets do not apply. An entry without a target shows as “stacks only” in the list.

## Use by AI {#ki}

Per entry you decide whether the built-in assistant and MCP connections (e.g. Claude Code) may use it: **Off**, **Read only** or **Read and write**. With **Write actions need approval** every write action waits until a person approves it. Under **Allowed for** you choose the built-in assistant, MCP or both.

The assistant only sees name, kind, purpose and targets – never the value. It can list the entries with the tool `list_vault_entries`; only a person can add, change or renew them.

With a GitHub token the assistant reads repositories and files and proposes pull requests – explained step by step under [GitHub token for the assistant](hb:tresor/ki-github). Every use checks exactly these rules and appears in the usage log.

Entries with **Read and write** cannot be used in stack secrets. That way a key the AI may write with never ends up in a container.

## Use and usage log {#protokoll}

The page of an entry lists under **Used by** every stack whose secrets or Git source use it, app catalogs and – for registry logins – image pulls and scans. The **usage log** lists every use: when, who (person, stack, CON10ER, assistant, MCP), what and with which result (ok, blocked, failed). Fetches of Git sources and image pulls appear at most once per hour. Lines are kept for 180 days.

## Tenants and permissions {#rechte}

Every tenant has its own vault. `vault:read` shows the entries (without values), where they are used and the log; `vault:manage` allows adding, changing, renewing, deleting and using them in stack secrets. Whoever could see or manage Git credentials before has these permissions automatically; the assistant role only has `vault:read`.

## What 0.5.0 took over {#uebernommen}

The update to 0.5.0 turned all **Git credentials** and **registry credentials** into vault entries – with the same ID and the same encrypted value. Stacks, app catalogs and image pulls keep working unchanged. Registry credentials used to apply to the whole installation; every tenant with hosts now has its own copy. Taken-over entries have no targets and no AI use; set them if you need them.
