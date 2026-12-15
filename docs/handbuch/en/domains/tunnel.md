---
title: Home servers without a fixed IP: gateway in tunnel mode
summary: Home servers behind DS-Lite or CGNAT cannot be reached from outside. In tunnel mode the gateway builds a WireGuard tunnel to GateControl itself – without port forwarding.
order: 35
related: [domains/proxy, domains/zertifikate, domains/probleme]
open_in: /domains/proxy
open_in_label: GateControl
keywords: [tunnel, wireguard, gateway, ds-lite, cgnat, carrier-grade nat, ipv4, ipv6, home server, nas, raspberry pi, port forwarding, router, fritzbox]
updated: 0.3.0
questions: My connection uses DS-Lite – how do I make my domains reachable? | How do I find out whether I have a public IPv4? | Do I need port forwarding on my router?
---

## What this is about {#worum}

Many home connections no longer have a public IPv4 of their own (**DS-Lite**, **CGNAT**). Requests from the internet then never reach your router, and port forwarding does not help.

In **tunnel** mode the gateway turns the direction around: it builds an encrypted WireGuard connection **to** GateControl itself. GateControl sends the requests back through this tunnel. You need no incoming port and no port forwarding. [Open in CON10ER: GateControl](app:/domains/proxy)

## Setting it up {#einrichten}

1. Connect CON10ER to GateControl (see [Connecting GateControl](hb:domains/proxy)).
2. Under **Domains → GateControl** click **Set up gateway** and choose the host.
3. CON10ER proposes **Tunnel** when the host has no public IPv4. Confirm the proposal.
4. CON10ER creates the gateway in GateControl, pairs it and starts the container. It only needs the right to create a network interface; it needs no incoming port.

The DNS records of your domains point to the public IP of GateControl as always. GateControl obtains the certificates; the home server needs none.

## Whether you have a public IPv4 {#ipv4}

Compare the WAN address in your router with the address a page such as `ifconfig.me` shows. If they differ, or the router's address starts with `100.64.` to `100.127.`, you have no public IPv4 of your own: use tunnel mode.
