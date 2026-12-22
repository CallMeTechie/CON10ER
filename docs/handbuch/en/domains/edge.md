---
title: CON10ER Edge
summary: The entrance built into the CON10ER server – ports and firewall, own IPs of tenants, forwarding through the agent, certificates, protection and troubleshooting.
order: 41
related: [domains/eingang, domains/routen-login, mandanten/eigene-ip, domains/routen]
open_in: /domains/ingress
open_in_label: Domains › Entrance
keywords: [edge, con10er edge, reverse proxy, firewall, port 80, port 443, acme, lets encrypt, http-01, certificate, agent, proxy stream, docker tcp, hsts, rate limit, access log, port in use, ipv6, docker network, unknown name, nothing here, 404]
updated: 0.11.0
questions: Which ports do I have to open? | Why does my host need the agent? | Why does my domain get no certificate? | What does "port in use" mean? | Why does it say "Nothing here"? | Why do all IPv6 visitors have the same address?
---

CON10ER Edge is a reverse proxy inside the CON10ER server. It accepts HTTP and HTTPS on port 80/443 and the TCP ports of the routes and forwards them to the services of the projects. No extra container and no proxy per host runs.

## Ports and firewall {#ports}

| Port | Purpose |
|---|---|
| 80/TCP | HTTP, redirect to HTTPS and the validation of Let’s Encrypt (HTTP-01) |
| 443/TCP | HTTPS with one certificate per hostname |
| Entry ports of TCP routes | e.g. 2222 for Git over SSH |

Open these ports in the server firewall and at your provider. You set the ports with `CON10ER_EDGE_HTTP_ADDR` (default `:80`) and `CON10ER_EDGE_HTTPS_ADDR` (default `:443`). In the container (user 65532) Docker allows ports below 1024 in the container's network anyway (`net.ipv4.ip_unprivileged_port_start=0`); with `install.sh --edge` Edge listens on 80/443 inside the container and the server publishes its ports 80/443 there, see [Installation](hb:erste-schritte/installation#edge). When CON10ER runs as a program without root, the process needs the permission for ports below 1024 (`CAP_NET_BIND_SERVICE`, e.g. `AmbientCapabilities=CAP_NET_BIND_SERVICE` in systemd).

When CON10ER's own HTTPS uses the same ports (with `install.sh --edge` 443 and 80 are preset), both share them: Edge answers the hostnames of its routes, the names of CON10ER itself go to the interface. The interface can also be an Edge route (target "CON10ER interface").

## Unknown names {#unbekannte-namen}

Every name whose DNS points to the server ends up at Edge, whoever set it up. If a name has no route, Edge shows a plain page "Nothing here" (404) without a redirect to HTTPS. If there is no matching certificate for the name, Edge refuses the HTTPS connection (`unrecognized_name`). A deleted app shows this page as well.

Over Edge you reach the interface and the API under:

- the public address (`CON10ER_PUBLIC_URL`),
- the domains of the server's Let’s Encrypt certificate or the names of your own certificate (wildcards do not count),
- the **more addresses of the interface** you enter under **Domains › Entrance › Change**,
- IP addresses, `localhost` and names in the home network (without a dot or with `.local`, `.lan`, `.home`, `.home.arpa`, `.internal`, `.intranet`, `.localdomain`, `.fritz.box`).

Under every name the connections of the agents, the validation of Let’s Encrypt, `/healthz` and `/readyz` stay reachable, over HTTPS also Git webhooks. While no public address is known, e.g. during the first setup, every name without a route still leads to the interface; **Domains › Entrance** then shows a hint.

> [!TIP]
> When you change `CON10ER_PUBLIC_URL`, the old name stays entered as another address so that nobody is locked out. Remove it there once you no longer need it. If you cannot get in under any name, the direct port 8080 (or an [SSH tunnel](hb:erste-schritte/installation#nur-lokal) to it) always helps.

## IP addresses and tenants {#ips}

Edge listens on the server address and on every own IP of a tenant (**Settings › Server › Network**). Routes of a tenant with an own IP answer **only** on that IP; routes of the tenant "Standard" and of tenants without an own IP answer on the server address. TCP ports count per IP: two tenants with own IPs can both use port 2222. If needed, `CON10ER_EDGE_SERVER_IPS` fixes which server addresses Edge binds.

The column **Port 80/443** under Settings › Server › Network shows whether Edge answers on the address. It is checked from the server; whether the address is also reachable from the internet depends on the provider's firewall as well.

## IPv6 and real addresses {#ipv6}

Docker publishes ports on IPv6 as well. If the container of CON10ER has no IPv6 address itself, a helper process of Docker accepts the connections, and all IPv6 visitors arrive with the same address, the one of the Docker network (e.g. `172.18.0.1`). Edge cannot tell them apart then:

- Rate limits and sign-in locks apply to all IPv6 visitors together. Reading requests to routes therefore get ten times the limit together; anything that could be used to try passwords keeps the normal limit.
- Access log and audit log only show the address of the Docker network.
- IP allow lists only check this address, too. Do not allow Docker networks (`172.16.0.0/12`) while this is the case, and do not enter them in `CON10ER_TRUSTED_PROXIES`.

If such requests arrive, **Domains › Entrance** shows a hint. This is how you solve it:

```bash Terminal
curl -fsSL https://con10er.com/install.sh | sh -s -- --update --ipv6
```

The script adds CON10ER to a Docker network of its own with IPv6 (`compose.ipv6.yaml`). It needs Docker 28 or newer and IPv6 on the server; the Docker service does not restart. CON10ER itself restarts, which takes a few seconds. The existing network stays as it is, other containers in it keep running. If Docker cannot do it, the script changes nothing. `--no-ipv6` undoes it. For new installations the script does this by itself.

> [!NOTE]
> With IPv6 CON10ER also finds the public IPv6 address of the server and enters it as AAAA in DNS zones it manages itself. So open ports 80 and 443 for IPv6 in the firewall first.

Without the script, create the file yourself and add it to `COMPOSE_FILE` in `.env`, see [Installation](https://github.com/CallMeTechie/CON10ER/blob/main/docs/installation.md#ipv6) (German). Do not change the existing network in `compose.yaml`: Docker Compose would have to create it anew, and as long as other containers are attached to it, CON10ER would stay stopped.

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
| "Nothing here" | The name has no route on this address. If the interface should appear there, see [Unknown names](#unbekannte-namen). |
| Visitors share one address | IPv6 visitors arrive with the address of the Docker network, see [IPv6](#ipv6). |
| Port in use | Another web server or proxy already listens on 80/443. Stop it or change the Edge ports. |
| No permission for ports below 1024 | `CAP_NET_BIND_SERVICE` is missing. |
| The address is on no interface | The tenant's IP is not set up on the operating system yet (Settings › Server › Network). |
| Port 80 not reachable (certificate) | A firewall or the provider blocks port 80; Let’s Encrypt checks over HTTP. |
| DNS does not point to this server | The A/AAAA record points elsewhere; the domain wizard names the target. |
| 502 "host not connected" | The agent of the host is disconnected; see Hosts. |
| Needs agent / update the agent | Install or update the agent. |
