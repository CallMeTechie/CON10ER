---
title: Choosing the way
summary: Wildcard at your own DNS provider or CON10ER as DNS server – pros and cons of both ways and which fits your server.
order: 20
related: [dns/delegation, dns/wildcard, dns/dns-server]
open_in: /domains/dns
open_in_label: Domains › DNS & certificates
keywords: [dns, wildcard, way, comparison, name server, recommendation, provider, port 53]
updated: 0.3.0
---

For your projects to be reachable under their own names, those names must point to GateControl, the public entrance. CON10ER offers two ways. Both deliver the same certificates from Let’s Encrypt, and you can decide differently per zone and switch later. [Open in CON10ER: Set up DNS](app:/domains/dns/new)

## The target is the IP of GateControl {#ziel}

Whichever way you take: all DNS records of your domains point to the public IP of **GateControl**, not to the host a project runs on. GateControl accepts the requests and passes them on through the gateway of the host. That is why it does not matter whether a host has a fixed IP or sits at home behind DS-Lite.

You find the IP of GateControl under **Domains › GateControl** and in every check as **target GateControl**. Without a connection to GateControl there is no public entrance (see [Connecting GateControl](hb:gatecontrol/anbinden#ohne)).

## The two ways compared {#vergleich}

| | Wildcard at the provider | CON10ER as DNS server |
|---|---|---|
| Who maintains the records? | your provider, `*.example.de` once | CON10ER, automatically per project |
| Port 53 needed? | no | yes, UDP and TCP from outside |
| API token needed? | for setting via API and DynDNS | no |
| Availability | at the provider | own second name server recommended |
| Names outside the wildcard | you enter them | CON10ER creates them |

## Wildcard at the provider {#wildcard}

Your domain stays where it is. You enter a **wildcard record** such as `*.example.de` once, pointing to GateControl. From then on every name under `example.de` that is not entered otherwise answers with GateControl's IP. CON10ER checks live whether the record arrives and sets it via your provider's API if you like.

Well suited if your domain already lives at Cloudflare, Hetzner, INWX, IONOS, OVH or deSEC, if port 53 is not free or your server is behind NAT. Details: [Wildcard at the provider](hb:dns/wildcard).

## CON10ER as DNS server {#dns-server}

You hand a subdomain such as `apps.example.de` to CON10ER with an NS record. CON10ER answers it with its built-in DNS server: every project gets its record automatically, and you see all records in one place.

This needs a public IP on which port 53 (UDP and TCP) is reachable from outside. Details: [CON10ER as DNS server](hb:dns/dns-server).

## What does CON10ER recommend? {#empfehlung}

The wizard looks at your server: if it has a fixed public IP that sits directly on it, it recommends CON10ER as DNS server for a subdomain – that saves the most work later. If the server is behind NAT or in a container network, it points out that port 53 must be forwarded; the wildcard way works without. Without a public IPv4 (DS-Lite, CGNAT), only the wildcard way remains; the records point to GateControl, and the host uses the gateway in tunnel mode.

## Switching later {#wechseln}

In **Domains › DNS & certificates** you choose the other way per zone. CON10ER asks before. Check the records at your provider after the switch: switching to the DNS server needs the delegation, switching to the wildcard needs the wildcard records – and you should remove the old delegation.
