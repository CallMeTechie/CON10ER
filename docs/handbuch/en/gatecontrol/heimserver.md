---
title: Home servers without a fixed IP: tunnel mode
summary: Home servers behind DS-Lite or CGNAT cannot be reached from outside. In tunnel mode the gateway builds a WireGuard tunnel to GateControl itself, without any port forwarding on the router.
order: 30
related: [gatecontrol/gateway, gatecontrol/anbinden, gatecontrol/probleme]
open_in: /domains/gatecontrol/gateway
open_in_label: Set up gateway
keywords: [tunnel, wireguard, gateway, ds-lite, cgnat, carrier-grade nat, ipv4, ipv6, home server, home network, nas, raspberry pi, port forwarding, router, fritzbox, dynamic ip, dyndns]
updated: 0.3.0
questions: My connection uses DS-Lite – how do I make my domains reachable? | How do I find out whether I have a public IPv4? | Do I need port forwarding on my router? | Do I need DynDNS for my home server?
---

## What this is about {#worum}

Many home connections no longer have a public IPv4 of their own (**DS-Lite**, **CGNAT**). Requests from the internet never reach your router then. Port forwarding does not help, and a changing IP makes it even harder.

In **tunnel** mode the gateway turns the direction around: it builds an encrypted WireGuard connection **to** GateControl itself. GateControl sends the requests back through this tunnel. You need no incoming port, no port forwarding and no DynDNS for the home server. [Open in CON10ER: Set up gateway](app:/domains/gatecontrol/gateway)

GateControl itself runs on a server with a fixed public IP, for example a small VPS.

## Setting up {#einrichten}

1. Connect CON10ER with GateControl (see [Connecting GateControl](hb:gatecontrol/anbinden)).
2. Under **Domains › GateControl** click **+ Set up gateway** and choose the home server.
3. CON10ER proposes **Tunnel** when it knows no public IPv4 of the host. Take the proposal.
4. CON10ER creates the gateway in GateControl, pairs it and starts the container. The container may only create a network interface for WireGuard; it needs no incoming port.

The DNS records of your domains point to the public IP of **GateControl** as always. GateControl gets the certificates; the home server needs none.

## Whether you have a public IPv4 {#ipv4}

Compare the WAN address in your router with the address a site like `ifconfig.me` shows:

- If both are **the same**, you have a public IPv4. Then **Direct** works too, if you forward the port of the gateway (default 8443) on your router to the server.
- If they **differ**, or the router address starts with `100.64.` to `100.127.`, you have no public IPv4 of your own. Take **Tunnel**.

When in doubt, take **Tunnel**. It works on every connection.

## What the router needs {#router}

Nothing incoming. The home server only has to be allowed out:

- HTTPS (TCP 443) to GateControl, for settings and heartbeat;
- WireGuard to the WireGuard port of GateControl (usually UDP 51820).

Almost every router allows this already.

## What to keep in mind {#hinweise}

- Every request crosses your line twice (in and out). For large downloads the upload of your connection is the limit.
- If your internet connection fails, the gateway shows **offline** in CON10ER. As soon as the line is back, it builds the tunnel again by itself.
- UDP routes only work in tunnel mode.
