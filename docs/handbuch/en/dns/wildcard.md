---
title: Wildcard at the provider
summary: Set a wildcard record at Cloudflare, Hetzner, INWX, IONOS, deSEC, Strato or another provider, create the API token and check it live.
order: 30
related: [dns/weg-waehlen, dns/dyndns, dns/probleme]
open_in: /domains/dns/new?way=wildcard
open_in_label: Set up DNS: wildcard
keywords: [wildcard, asterisk, api token, cloudflare, hetzner, inwx, ionos, desec, strato, dns-01, a record, aaaa]
updated: 0.3.0
---

With the wildcard way your domain stays at your DNS provider. You point `*.example.de` to your server's IP once, and every project under `example.de` is reachable without further DNS work.

## Setting it up {#einrichten}

1. Open **Domains › DNS & certificates**, click **Set up zone (guided)**, then **To the wildcard way**. [Open in CON10ER: set up wildcard](app:/domains/dns/new?way=wildcard)
2. Enter your domain, e.g. `example.de`. CON10ER looks up its name servers and suggests the provider (“Detected via the name servers of example.de”).
3. Choose the **DNS provider**. For Cloudflare, Hetzner, INWX, IONOS and deSEC, CON10ER can set records via the API; for Strato and others you enter them yourself.
4. Store the **API token** (see below) and click **Check**.
5. The step **Check the wildcard record** shows expected and actual values. Click **Set via API** or enter the records yourself: name `*`, type `A` with your server's IPv4 and, if available, type `AAAA` with its IPv6, TTL 300.
6. As soon as the records are visible, **Done** becomes active.

## API token {#token}

CON10ER needs the token for three things: setting the wildcard via the API, certificates via DNS-01 (for wildcard certificates such as `*.example.de`) and DynDNS. It is stored encrypted and never shown again. Give the token as few rights as possible – only the one zone, only DNS.

### Cloudflare {#cloudflare}

In the Cloudflare dashboard: **My Profile › API Tokens › Create Token**, template **Edit zone DNS**. Under **Zone Resources** select only the one zone. Copy the token shown into CON10ER. Make sure records CON10ER checks are set to **DNS only** (grey cloud); traffic routed through the Cloudflare proxy shows a different IP.

### Hetzner {#hetzner}

Hetzner manages DNS zones in the Hetzner Console. In the project that holds your zone, create a token with **Read & Write** under **Security › API tokens**. CON10ER uses the Hetzner Cloud API (`api.hetzner.cloud`) for zones and records.

### INWX {#inwx}

INWX works with user name and password. Best create a dedicated **API user** without two-factor sign-in that may only manage DNS, and enter it in CON10ER as `user:password`. CON10ER refuses accounts with a second factor with a hint.

### IONOS {#ionos}

Create an **API key** in the IONOS developer portal. It consists of a prefix and a secret; in CON10ER you enter both as `prefix.secret`. The domain must be in the same contract.

### deSEC {#desec}

At deSEC create a token under **Token Management**, ideally limited to the domain. deSEC does not accept TTLs below 3600 seconds; CON10ER uses 3600 there.

### Strato {#strato}

Strato offers no API for DNS records. Enter the wildcard record yourself in the customer login under **Domain management**. CON10ER still checks live whether it arrives. DynDNS and DNS-01 via the API are not possible here.

### Other providers {#andere}

Every provider that allows A and AAAA records with `*` as name works. Enter the records in its interface; CON10ER checks them live.

## Live check {#pruefen}

Every 15 seconds CON10ER asks `1.1.1.1`, `8.8.8.8` and your zone's name servers (without caches) for `*.example.de`. It also asks for a random name such as `zufall-4c1e.example.de`: if that resolves to your IP, the wildcard really works. The column **Found (live)** shows what the world currently sees.

## Set via API {#per-api}

**Set via API** sets the wildcard records (A and AAAA) using the token. CON10ER replaces existing values for the same name; other records of the zone stay untouched. Every change is in the audit log. The AI assistant can do this too – as a plan you approve.

## Certificates via DNS-01 {#dns-01}

For a wildcard certificate, Let’s Encrypt must see that the domain is yours: CON10ER briefly creates a TXT record `_acme-challenge` for that (DNS-01). With the wildcard way this needs an API token. Single names also get their certificate via HTTP-01 without a token.
