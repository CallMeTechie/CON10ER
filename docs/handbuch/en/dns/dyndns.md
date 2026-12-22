---
title: DynDNS
summary: When the public IP of GateControl can change – CON10ER watches it and updates the wildcard records via the provider's API.
order: 60
related: [dns/wildcard, dns/probleme]
open_in: /domains/dns
open_in_label: Domains › DNS & certificates
keywords: [dyndns, dynamic ip, home server, ip change, wildcard, api token]
updated: 0.3.0
---

A VPS usually has a fixed IP. At home or with some providers it changes, though, e.g. after a forced reconnect. Then your DNS records point nowhere. **DynDNS** in CON10ER takes care of that.

## When do I need it? {#wann}

Only if the public IP of **GateControl** can change: all records point to GateControl. Hosts in a home network do not need it, they use the gateway in tunnel mode. Without a GateControl connection DynDNS follows the IP of this server (e.g. behind a reverse proxy of your own). With a fixed IP leave it off. DynDNS is available for the wildcard way with a provider that has an API (Cloudflare, Hetzner, INWX, IONOS, OVH, deSEC) and a stored token.

## Switching it on {#einrichten}

In the wildcard wizard under **DynDNS (optional)** or in the zone card with **DynDNS: follow IP changes**. You need the permission `dns:manage`.

## How it works {#funktionsweise}

Every 5 minutes CON10ER asks GateControl for its public IPv4 and IPv6 (without GateControl: Cloudflare and Google for the server's). If something changed, it sets the A and AAAA records of the wildcard names again via the API. Every change is in the audit log and goes as event `dns.dyndns.updated` to your notification channels; if the change fails, you also see the error in the zone card.

> [!WARNING]
> Behind DS-Lite or CGNAT your connection has no public IPv4 of its own. DynDNS does not help for IPv4 then; use the gateway in tunnel mode for the host.
