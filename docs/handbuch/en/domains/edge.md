---
title: CON10ER Edge
summary: The entrance built into the CON10ER server – ports and firewall, own IPs of tenants, forwarding through the agent, certificates, protection and troubleshooting.
order: 41
related: [domains/eingang, domains/routen-login, mandanten/eigene-ip, domains/routen]
open_in: /domains/ingress
open_in_label: Domains › Entrance
keywords: [edge, con10er edge, reverse proxy, firewall, port 80, port 443, acme, lets encrypt, http-01, certificate, agent, proxy stream, docker tcp, hsts, rate limit, access log, port in use]
updated: 0.4.0
questions: Which ports do I have to open? | Why does my host need the agent? | Why does my domain get no certificate? | What does "port in use" mean?
---

CON10ER Edge is a reverse proxy inside the CON10ER server. It accepts HTTP and HTTPS on port 80/443 and the TCP ports of the routes and forwards them to the services of the projects. No extra container and no proxy per host runs.

## Ports and firewall {#ports}

| Port | Purpose |
|---|---|
| 80/TCP | HTTP, redirect to HTTPS and the validation of Let’s Encrypt (HTTP-01) |
| 443/TCP | HTTPS with one certificate per hostname |
| Entry ports of TCP routes | e.g. 2222 for Git over SSH |

Open these ports in the server firewall and at your provider. You set the ports with `CON10ER_EDGE_HTTP_ADDR` (default `:80`) and `CON10ER_EDGE_HTTPS_ADDR` (default `:443`). In the container (user 65532) Docker allows ports below 1024 in the container's network anyway (`net.ipv4.ip_unprivileged_port_start=0`); with `install.sh --edge` Edge listens on 80/443 inside the container and the server publishes its ports 80/443 there, see [Installation](hb:erste-schritte/installation#edge). When CON10ER runs as a program without root, the process needs the permission for ports below 1024 (`CAP_NET_BIND_SERVICE`, e.g. `AmbientCapabilities=CAP_NET_BIND_SERVICE` in systemd).

When CON10ER's own HTTPS uses the same ports (with `install.sh --edge` 443 and 80 are preset), both share them: Edge answers the hostnames of its routes, all other requests go to CON10ER itself. The interface can also be an Edge route (target "CON10ER interface").

## IP addresses and tenants {#ips}

Edge listens on the server address and on every own IP of a tenant (**Settings › Server › Network**). Routes of a tenant with an own IP answer **only** on that IP; routes of the tenant "Standard" and of tenants without an own IP answer on the server address. TCP ports count per IP: two tenants with own IPs can both use port 2222. If needed, `CON10ER_EDGE_SERVER_IPS` fixes which server addresses Edge binds.

The column **Port 80/443** under Settings › Server › Network shows whether Edge answers on the address. It is checked from the server; whether the address is also reachable from the internet depends on the provider's firewall as well.

## Forwarding to the services {#agent}

- **Services on the host of CON10ER** are reached directly through the container IP in the project network.
- **Services on other hosts** are reached through the **existing agent connection**: the agent resolves `<service>.<network>` through the Docker API and connects. No port is published on the host.
- **Hosts only connected over Docker TCP without an agent** need the agent for domains; their routes show "needs agent".
- An older agent without the proxy stream shows "update the agent".

Edge and agent only connect to container addresses in project networks – never to the host itself, loopback or metadata addresses.

## Certificates {#zertifikate}

Edge obtains one certificate per hostname from Let’s Encrypt (ACME HTTP-01) and renews it when less than 30 days are left. Certificates are stored encrypted in the database; state and expiry are shown under **Domains › DNS & certificates**, warnings come through the notifications. Set the ACME account (e-mail) and the staging CA under Domains › Entrance › Change; `CON10ER_EDGE_ACME_DIRECTORY` fixes the directory (e.g. Pebble for tests). Wildcard certificates via DNS-01: see [Wildcard certificates](hb:domains/wildcard-zertifikate).

## Protection and access log {#schutz}

Per route: redirect to HTTPS, HSTS (default max-age 6 months), maximum upload size, IP allow lists, rate limit (default 100 requests per minute and IP, adjustable per route; static files do not count, see [IP allow list and rate limit](hb:domains/routen-login#weitere)) and the [route login](hb:domains/routen-login). Edge has **no WAF**. The access log stores requests and TCP connections; you set how long it is kept (default 14 days).

## Troubleshooting {#fehlersuche}

| Message | Cause and fix |
|---|---|
| Port in use | Another web server or proxy already listens on 80/443. Stop it or change the Edge ports. |
| No permission for ports below 1024 | `CAP_NET_BIND_SERVICE` is missing. |
| The address is on no interface | The tenant's IP is not set up on the operating system yet (Settings › Server › Network). |
| Port 80 not reachable (certificate) | A firewall or the provider blocks port 80; Let’s Encrypt checks over HTTP. |
| DNS does not point to this server | The A/AAAA record points elsewhere; the domain wizard names the target. |
| 502 "host not connected" | The agent of the host is disconnected; see Hosts. |
| Needs agent / update the agent | Install or update the agent. |
