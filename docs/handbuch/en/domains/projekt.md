---
title: Giving a project a domain
summary: You give a stack a domain, CON10ER proposes per service how it is reachable, creates the routes, removes host ports that are no longer needed and obtains the certificates.
order: 5
related: [domains/proxy, domains/zertifikate, domains/probleme, stacks/deploy-und-rollback]
open_in: /stacks
open_in_label: Stacks
keywords: [domain, project, stack, service, subdomain, main domain, path, tcp, internal only, host port, ports, database, wildcard, dns, a record, aaaa, proposal, assign domain, mqtt, nextcloud, adminer, basic auth]
updated: 0.3.0
questions: How do I give my project a domain? | Which services become public and which stay internal? | Why is my database not reachable from outside? | Path or subdomain? | Which DNS records do I need?
---

## What this is about {#worum}

A project (a stack) usually consists of several containers: the application itself, a database, maybe Redis, a worker for background jobs and an admin tool. Only some of them should be reachable from outside. You give the project **one** domain, for example `shop.example.de`, and CON10ER distributes it over the services:

- the application gets the **main domain** `shop.example.de`,
- an API or an admin tool gets a **subdomain** such as `api.shop.example.de` or `admin.shop.example.de`,
- services that do not speak HTTP (such as MQTT) get a **TCP port** on the proxy,
- database, cache and worker stay **internal only** in the network of the project.

The [built-in proxy](hb:domains/proxy) then accepts all requests and forwards them to the right container. The containers no longer need ports of their own on the host.

## How to do it {#vorgehen}

There are two ways that do the same:

- **Stack list**: click **Assign domain** in the **Domain** column. A wizard guides you through three steps: domain and DNS, services, summary.
- **Stack → “Domains” tab**: enter the domain, look at the proposal, change it per service if needed and click **Apply** under **Preview: what changes**.

Step by step:

1. **Enter the domain**, for example `shop.example.de`. CON10ER shows the DNS records needed right away and checks live whether they already point to your server.
2. **Check the public IP of the host** under **Target IP**. If CON10ER does not know it yet, enter it once (IPv4, IPv6 optional). It applies to all projects on this host.
3. **Check the proposal**: per service you see how it should be reachable, at which address and **why**. If something does not fit, pick something else under **Reachable as**. **adjust** changes the subdomain, the path or the port on the proxy.
4. **Read the preview**: which host ports go away, which routes and certificates are added, which containers are recreated.
5. **Apply** (or **Assign domain** in the wizard). CON10ER creates the routes, writes a new revision of compose.yaml without the host ports that are no longer needed and deploys it. If a backup target is set up, it backs up the stack first. The scan policy applies as for every deploy.

You see the deploy as an operation of the stack as usual; everything is in the audit log.

## How CON10ER decides {#entscheidung}

The proposal comes from the image, the ports and compose.yaml. The rules, in this order:

1. **Known internal services stay internal.** Databases (postgres, mysql, mariadb, mongo, …), caches (redis, valkey, memcached), message brokers (rabbitmq without management UI, nats, kafka) and search indexes (elasticsearch, opensearch, meilisearch) are only used by the other services of the project.
2. **Workers without a port stay internal.** A service named for example `worker`, `cron` or `queue` without a port runs background jobs.
3. **Admin tools get a protected subdomain.** adminer, phpMyAdmin, pgAdmin, Grafana and similar end up under `admin.<domain>` (Grafana under `grafana.<domain>`) with **Basic Auth**, user `admin` and a generated password you see only once. If you use CON10ER from a public address, it also proposes an **IP allow list** with exactly that address.
4. **Non-HTTP gets a TCP port.** MQTT (1883/8883), mail (25, 465, 587, 993), SSH or game servers (e.g. Minecraft 25565) run as TCP routes. For MQTT the proxy accepts TLS on port 8883 and forwards to 1883 in the container; the certificate comes from the proxy.
5. **Web services**: a service counts as web service if it has a typical HTTP port (80, 8080, 3000, 8000, 5000, …), whether under `ports`, `expose` or as `EXPOSE` in the image. compose.yaml wins over the image. The **most likely main service** gets the main domain. Hints: it publishes port 80 or 443, it is called `web`, `app`, `frontend`, `nginx` or `caddy`, and it is at the start of the `depends_on` chain (it uses the others, nobody uses it). All other web services get a subdomain with their name, an API therefore `api.<domain>` (alternative: path `/api`).
6. **Everything else stays internal**, for example an unknown port. CON10ER keeps the host ports of such services so that nothing breaks unnoticed.

You can decide yourself with labels in compose.yaml:

```yaml
services:
  shop:
    image: ghcr.io/acme/shop
    labels:
      con10er.domain: main      # this service gets the main domain
      con10er.http.port: "8080" # it speaks HTTP on this port
```

## Examples {#beispiele}

### Nextcloud {#nextcloud}

`app` (nextcloud), `db` (mariadb), `redis` (valkey) and `cron` (same image, no port).

| Service | Reachable as | Why |
|---|---|---|
| app | main domain `cloud.example.de` | web service on port 80, uses db and redis |
| db | internal only | database |
| redis | internal only | cache, only used by app |
| cron | internal only | background jobs, no port |

One DNS record is enough: `cloud.example.de` A to the IP of the server.

### Shop with API and admin {#shop}

`web` (nginx, port 443 published), `api`, `adminer`, `db` (postgres), `redis`, `worker`.

| Service | Reachable as | Address |
|---|---|---|
| web | main domain | `https://shop.example.de` |
| api | subdomain | `https://api.shop.example.de` |
| adminer | subdomain, Basic Auth | `https://admin.shop.example.de` |
| db, redis, worker | internal only | – |

Because two names are below `shop.example.de`, CON10ER proposes a **wildcard record**: `shop.example.de` and `*.shop.example.de`, both as A (and AAAA) to your server. If a DNS provider is set up for the zone (see [Certificates](hb:domains/zertifikate)), the proxy obtains a wildcard certificate via DNS-01, otherwise one per name via HTTP-01.

### MQTT broker {#mqtt}

`mqtt` (eclipse-mosquitto) gets a TCP port: `mqtt.shop.example.de:8883`. Devices connect with MQTT over TLS; the proxy checks the name (SNI), decrypts and forwards to port 1883 in the container. If 8883 is taken on the host, pick another port with **adjust**.

## Path or subdomain? {#pfad-oder-subdomain}

- A **subdomain** (`api.shop.example.de`) is almost always the better choice: the application gets requests exactly as it expects them, cookies and redirects work without changes.
- A **path** (`shop.example.de/api`) saves a DNS name. The proxy forwards the path unchanged, so the application has to answer under `/api` (many APIs do). Applications that assume they live at `/` need a setting such as “base URL”.

## Why databases stay internal {#datenbanken}

A database on the internet is one of the most common ways in: scanners try default passwords and known flaws on ports 5432, 3306 or 27017 around the clock. The application reaches the database without a host port through the network of the project, under the name of the service (`db:5432`). That is why CON10ER removes the host port and warns you in the preview: “Anyone who used port 5432 directly needs an SSH tunnel afterwards”.

If you need access from your computer, use an SSH tunnel:

```bash
ssh -L 5432:localhost:5432 you@server   # if the port is published on 127.0.0.1
```

Ports published only on `127.0.0.1` (`127.0.0.1:5432:5432`) stay: they are not reachable from outside anyway.

## What changes in compose.yaml {#compose}

CON10ER removes the entries under `ports` of the services that now run through the proxy or stay internal. Comments and order stay. This creates a new revision; the **History** tab shows the difference and lets you roll back. UDP ports and ports on `127.0.0.1` stay. The proxy cannot reach services with `network_mode: host` in the project network; they stay as they are.

The proxy joins the network of the project (usually `<stack>_default`). Only services whose ports go away are recreated; the others keep running.

## When the services change {#nachziehen}

If a service is added or removed, the **Domains** tab shows a notice. **Propose again** gives you the proposal for the current state; check it and apply it. Routes of services that no longer exist are removed.

## With the assistant, over MCP and the REST API {#assistent}

The AI assistant uses the same tools: `domains_propose` reads the proposal, `domains_apply` becomes a plan with single steps (routes, host ports in a new revision, certificates, a test of all addresses with rollback on failure). If DNS records are missing, a **DU step** comes first: you set the records at your provider, CON10ER keeps checking and continues by itself once they are visible. There is no DU step when CON10ER can set the records itself: if the domain lies in a zone with a provider API token (**Domains › DNS & certificates**), the step `domains_dns` sets them through the token – in the “Assign domain” wizard this is **Set now**. If CON10ER is the zone’s DNS server, the records appear with the routes automatically. With **Backup before changes** in the rules, a backup of the stack is added.

Over the REST API:

```http
POST /api/v1/stacks/{stackId}/domains/proposal   {"domain": "shop.example.de"}
POST /api/v1/stacks/{stackId}/domains            {"domain": "shop.example.de", "apply": "plan"}
```

With `"apply": "plan"` nothing changes right away; an approval request is created. Assistant accounts can only work this way.

## Swarm and Kubernetes {#swarm}

Domains per project exist for Compose stacks on Docker and Podman. In a swarm you create routes under **Domains → Proxy** yourself (project = name of the swarm stack); the proxy runs as a swarm service there. In Kubernetes an ingress does this job.

## Troubleshooting {#fehlersuche}

**DNS “points elsewhere”**: the name resolves to another IP. Check A and AAAA at your provider. An old AAAA record pointing to another server is the most common cause: browsers then use IPv6 and end up elsewhere.

**DNS “missing”**: the record is not there yet or not yet distributed. New records are usually visible after a few minutes; with a long TTL of old records it can take hours.

**“Host IP not set”**: enter the public address of the host under **Target IP**. Behind NAT that is the address of your router, which has to forward ports 80 and 443 to the host.

**Certificate stays at “being issued”**: for HTTP-01, port 80 must be reachable from outside and the DNS record must be right. More under [When something goes wrong](hb:domains/probleme).

**502 Bad Gateway**: the proxy does not reach the service. Is the container running? Is the port right (**Address** column, **adjust**)? If the service speaks HTTPS instead of HTTP, CON10ER detects that on port 443 or 8443.

**404 from the proxy**: no name matches. Check the spelling of the domain and whether the route is listed in the overview under **Domains**.

**Port on the proxy taken**: a TCP port (such as 8883) is already used on the host. Pick another one with **adjust**.

**“Domain proposal not applied”**: the stack has no domain yet, or you changed something that is not applied yet.
