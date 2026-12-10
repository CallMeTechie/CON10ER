---
title: Registry credentials
summary: Store credentials for private registries. CON10ER uses them for pulls on the hosts, for scans and for the update check.
order: 40
runtimes: [docker]
related: [container/images, schwachstellen/scans, hosts/labels]
open_in: /settings?tab=registries
open_in_label: Settings › Registries
keywords: [registry, private registry, ghcr, docker hub, harbor, credentials, token, pull, ca, login]
updated: 0.2.0
---

Without credentials CON10ER pulls images publicly and anonymously. For private registries such as `ghcr.io`, your own Harbor or a Docker Hub account with higher limits you store credentials.

## Add a registry {#hinzufuegen}

1. Open **Settings › Registries** and click **Add registry**. [Open in CON10ER: Registries](app:/settings?tab=registries)
2. Enter the **Registry host**, without `https://`, optionally with a port.
3. Enter **User** and **Token or password**. A token with read access is enough.
4. Choose what they are used for: **Image pulls on the hosts** and/or **Vulnerability scans**.
5. Click **Save and test**.

## Scope {#geltung}

Under **Applies to environments** you limit the credentials to hosts with certain labels. Empty means all environments. For an image the longest matching registry host wins, for example `ghcr.io/company` before `ghcr.io`.

## How they are used {#verwendung}

- **Pull:** the server passes the credentials to the host for this one pull only. Nothing is stored on the host.
- **Scan:** Grype or Trivy get them as an environment variable of the short-lived scan container.
- **Own CA:** applies to the test, the update check and the server's tag suggestions. The Docker daemon of the hosts needs it under `/etc/docker/certs.d` as well.

Whoever has `registry:manage` may manage them. Secrets are encrypted and never shown again.
