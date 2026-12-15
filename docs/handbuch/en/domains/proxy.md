---
title: Connecting GateControl
summary: GateControl is the public entrance (optional). On every host a slim gateway connects the project networks; CON10ER creates the routes in GateControl and keeps them current.
order: 10
related: [domains/tunnel, domains/zertifikate, domains/oberflaeche, domains/probleme]
open_in: /domains/proxy
open_in_label: GateControl
keywords: [gatecontrol, gateway, reverse proxy, domain, hostname, route, integration token, installation, license, route login, ip allow list, hsts, redirect, access log, tcp, conflict]
updated: 0.3.0
questions: How do I make a container reachable under a domain? | Do I need GateControl? | Do my containers still need ports on the host? | How do I protect a page with a login?
---

## What GateControl does {#was}

**GateControl** is the public entrance of your services. It accepts the requests from the internet (HTTPS on port 443, TCP ports), obtains the certificates and forwards every domain through a **gateway** to the right container.

GateControl is **optional**. Without it your services are only reachable internally: in the project network or through a reverse proxy of your own (see [CON10ER behind a reverse proxy](hb:betrieb/reverse-proxy)). The routes stay stored in CON10ER. [Open in CON10ER: GateControl](app:/domains/proxy)

## Connecting {#verbinden}

1. In GateControl, create an API token with the scope **integration**.
2. In CON10ER open **Domains → GateControl** and enter the **server URL** (for example `https://gc.example.de`) and the token.
3. CON10ER checks the server and the version of the interface, registers this installation and stores the token encrypted.

A CON10ER installation connects to exactly one GateControl. GateControl needs an edition with API tokens, HTTP and TCP routes.

## A gateway per host {#gateway}

On every host whose services should be public, a small container `con10er-gateway` runs. It reaches the services in the project network by Docker DNS and needs **no** Docker socket and no host network. The containers no longer need ports on the host. The mode decides how GateControl reaches the gateway:

- **Direct:** for a server with a fixed public IP. GateControl connects via mTLS to one port of the host (default 8443).
- **Tunnel:** for home servers without a public IPv4, see [Gateway in tunnel mode](hb:domains/tunnel).
- **Local:** when GateControl runs on the same machine.

CON10ER proposes the mode from the IP addresses, pairs the gateway automatically through the integration token and decides the version of the gateway.

## Adding a domain {#domain}

1. Open **Domains** and click **+ Add domain**. [Open in CON10ER: Domains](app:/domains)
2. Choose the host, enter the **hostname** (optionally a **path** such as `/api`) and choose project, service and port **inside the container**.
3. Save. CON10ER syncs the route with GateControl right away.

The DNS record of the domain points to the public IP of **GateControl**, not to the host's. If the hostname already exists in GateControl as a manual route, CON10ER does not take it over and shows a **conflict**.

## Non-HTTP services (TCP) {#tcp}

For services without HTTP (MQTT, SSH for Git, games) you add a **TCP route** with an entry port. GateControl forwards the connection as it is; TLS is spoken by the service itself. An entry port counts for all hosts together and belongs to exactly one route. Ports 22, 80, 443 and 51820 belong to GateControl.

## Defaults and protection per route {#schutz}

Under **Defaults for new routes** you set what applies to every domain: **redirect HTTP to HTTPS**, **HSTS** and an **upload limit**. Per domain you can override them and also set an **IP allow list** or switch on the **route login (GateControl)**. The login method and further protection (WAF, geo, rate limit) are set in GateControl; CON10ER only shows them.

## Access log {#log}

The **access log** comes from GateControl and shows only the routes of this installation: time, status, domain, request, target and duration.
