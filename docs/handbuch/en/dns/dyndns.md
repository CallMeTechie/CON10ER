---
title: DynDNS
summary: When the public IP can change – CON10ER watches it and updates the wildcard records via the provider's API.
order: 60
related: [dns/wildcard, dns/probleme]
open_in: /domains/dns
open_in_label: Domains › DNS & certificates
keywords: [dyndns, dynamic ip, home server, ip change, wildcard, api token]
updated: 0.3.0
---

A VPS usually has a fixed IP. At home or with some providers it changes, though, e.g. after a forced reconnect. Then your DNS records point nowhere. **DynDNS** in CON10ER takes care of that.

## When do I need it? {#wann}

Only if your server's public IP can change. With a fixed IP leave it off. DynDNS is available for the wildcard way with a provider that has an API (Cloudflare, Hetzner, INWX, IONOS, deSEC) and a stored token.

## Switching it on {#einrichten}

In the wildcard wizard under **DynDNS (optional)** or in the zone card with **DynDNS: follow IP changes**. You need the permission `dns:manage`.

## How it works {#funktionsweise}

Every 5 minutes CON10ER asks Cloudflare and Google which IPv4 and IPv6 the server appears with on the internet. If something changed, it sets the A and AAAA records of the wildcard names again via the API. Every change is in the audit log and goes as event `dns.dyndns.updated` to your notification channels; if the change fails, you also see the error in the zone card.

> [!WARNING]
> Behind DS-Lite or CGNAT your connection has no public IPv4 of its own. DynDNS does not help for IPv4 then; use the tunnel later.
