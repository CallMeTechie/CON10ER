---
title: Choosing the entrance
summary: Where requests from the internet arrive – GateControl, CON10ER Edge in the server or no public entrance. Routes, proposals and domains stay the same.
order: 40
related: [domains/edge, domains/routen-login, gatecontrol/anbinden, mandanten/eigene-ip]
open_in: /domains/ingress
open_in_label: Domains › Entrance
keywords: [entrance, ingress, edge, con10er edge, gatecontrol, reverse proxy, switch, 80, 443]
updated: 0.4.0
questions: Edge or GateControl? | Can I change the entrance later? | What happens to my routes when I switch?
---

The **entrance** is where requests from the internet arrive. CON10ER knows three ways; you choose under **Domains › Entrance**:

| Entrance | When does it fit? |
|---|---|
| **CON10ER Edge** | Everything should arrive at the CON10ER server. Edge is built into the server, needs no extra container and no proxy per host. Tenants can get their own IP addresses. |
| **GateControl** | You already run GateControl. A container gateway runs per host; protection such as the WAF and geo filters is set in GateControl. |
| **None** | No public routes. Services are only reachable internally, or you run your own reverse proxy. |

## What stays the same {#gleich}

Routes, domain proposals, the domain wizard and the interface are the same for every entrance. Only the backend of the sync changes: with GateControl CON10ER creates the routes through its API, with Edge the server serves them itself. DNS targets follow the entrance: with GateControl its public IP, with Edge the tenant's IP or – without an own IP – the server's.

## Switching {#wechseln}

Platform administrators choose the entrance. You can switch at any time:

1. Open **Domains › Entrance** and click the new entrance.
2. Confirm. CON10ER removes the routes from the old entrance (with GateControl the managed routes are deleted there, the gateways keep running) and hands them to the new one.
3. Certificates are fetched again, with Edge by ACME HTTP-01 per hostname.
4. Adjust DNS records: when CON10ER runs the zone itself this happens automatically. With another provider the domain wizard shows the new targets.

The assistant can prepare the switch as a plan (tool `ingress_set`); you approve it yourself.

## Edge or GateControl? {#auswahl}

- **Edge** if everything should arrive at this server, tenants need own IPs or you do not want to run a second service.
- **GateControl** if you already use it, want to connect home servers without a fixed IP through a tunnel, or need its WAF. CON10ER Edge has no WAF; there IP allow lists, rate limits and the route login protect routes.
