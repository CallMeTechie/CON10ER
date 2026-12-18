---
title: Registry credentials
summary: Store credentials for private registries. CON10ER uses them for pulls on the hosts, for scans and for the update check.
order: 40
runtimes: [docker]
related: [container/images, schwachstellen/scans, hosts/labels, tresor/ueberblick]
open_in: /settings/tenant/tresor?art=registry
open_in_label: Vault › Registry
keywords: [registry, private registry, ghcr, docker hub, harbor, credentials, token, pull, ca, login]
updated: 0.5.0
---

Without credentials CON10ER pulls images publicly and anonymously. For private registries such as `ghcr.io`, your own Harbor or a Docker Hub account with higher limits you store credentials.

## Add a registry {#hinzufuegen}

Since 0.5.0 registry credentials live in the tenant's **vault**; **Settings › Server › Registries** only points there.

1. Open **Settings › Tenant › Vault**, click **Add entry** and choose **Registry login**. [Open in CON10ER: Vault](app:/settings/tenant/tresor?art=registry)
2. Enter the **Registry**, without `https://`, optionally with port or path.
3. Enter **User name** and **Password or token**. A token with read access is enough.
4. Under **Registry use** choose what they are used for: **For image pulls** and/or **For vulnerability scans**.
5. Save and check the login on the page of the entry with **… › Test login**.

## Scope {#geltung}

Credentials apply to the hosts of the tenant the entry belongs to. Under **Applies to hosts with labels** you limit them to hosts with certain labels. Empty means all hosts of the tenant. For an image the longest matching registry host wins, for example `ghcr.io/company` before `ghcr.io`.

## How they are used {#verwendung}

- **Pull:** the server passes the credentials to the host for this one pull only. Nothing is stored on the host.
- **Scan:** Grype or Trivy get them as an environment variable of the short-lived scan container.
- **Own CA:** applies to the test, the update check and the server's tag suggestions. The Docker daemon of the hosts needs it under `/etc/docker/certs.d` as well.

Whoever has `vault:manage` may manage them. Values are encrypted and never shown again; every use is in the usage log of the entry.
