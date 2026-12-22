---
title: Giving a project a domain
summary: You give a stack a domain, CON10ER proposes per service how it is reachable, creates the routes, removes host ports that are no longer needed and obtains the certificates.
order: 5
related: [gatecontrol/anbinden, gatecontrol/gateway, gatecontrol/zertifikate, gatecontrol/probleme, stacks/deploy-und-rollback]
open_in: /stacks
open_in_label: Stacks
keywords: [additional name, alias, www, redirect, 301, edge, domain, project, stack, service, subdomain, main domain, path, tcp, internal only, host port, ports, database, wildcard, dns, a record, aaaa, proposal, assign domain, mqtt, nextcloud, adminer, route login, gateway, gatecontrol]
updated: 0.8.1
questions: How do I give my project a domain? | Which services become public and which stay internal? | Why is my database not reachable from outside? | Path or subdomain? | Which DNS records do I need?
---

## What this is about {#worum}

A project (a stack) usually consists of several containers: the application itself, a database, maybe Redis, a worker for background jobs and an admin tool. Only some of them should be reachable from outside. You give the project **one** domain, for example `shop.example.de`, and CON10ER distributes it over the services:

- the application gets the **main domain** `shop.example.de`,
- an API or an admin tool gets a **subdomain** such as `api.shop.example.de` or `admin.shop.example.de`,
- services that do not speak HTTP (such as MQTT) get a **TCP port** on GateControl,
- database, cache and worker stay **internal only** in the network of the project.

[GateControl](hb:gatecontrol/anbinden) then accepts all requests and forwards them through the gateway of the host to the right container. The containers no longer need ports of their own on the host.

## How to do it {#vorgehen}

There are two ways that do the same:

- **Stack list**: click **Assign domain** in the **Domain** column. A wizard guides you through three steps: domain and DNS, services, summary.
- **Stack → “Domains” tab**: enter the domain, look at the proposal, change it per service if needed and click **Apply** under **Preview: what changes**.

Step by step:

1. **Enter the domain**, for example `shop.example.de`. CON10ER shows the DNS records needed right away and checks live whether they already point to GateControl.
2. **Check gateway and DNS target.** **Gateway** shows the gateway of the host with its mode, **DNS target** the public IP of GateControl. If the host has no gateway yet, set it up first (see [Gateway per host](hb:gatecontrol/gateway)).
3. **Check the proposal**: per service you see how it should be reachable, at which address and **why**. If something does not fit, pick something else under **Reachable as**. **adjust** changes the subdomain, the path or the port on GateControl.
4. **Read the preview**: which host ports go away, which routes and certificates are added, which containers are recreated.
5. **Apply** (or **Assign domain** in the wizard). CON10ER creates the routes, writes a new revision of compose.yaml without the host ports that are no longer needed and deploys it. If a backup target is set up, it backs up the stack first. The scan policy applies as for every deploy.

You see the deploy as an operation of the stack as usual; everything is in the audit log.

## How CON10ER decides {#entscheidung}

The proposal comes from the image, the ports and compose.yaml. The rules, in this order:

1. **Known internal services stay internal.** Databases (postgres, mysql, mariadb, mongo, …), caches (redis, valkey, memcached), message brokers (rabbitmq without management UI, nats, kafka) and search indexes (elasticsearch, opensearch, meilisearch) are only used by the other services of the project.
2. **Workers without a port stay internal.** A service named for example `worker`, `cron` or `queue` without a port runs background jobs.
3. **Admin tools get a protected subdomain.** adminer, phpMyAdmin, pgAdmin, Grafana and similar end up under `admin.<domain>` (Grafana under `grafana.<domain>`) with the **route login (GateControl)**; you set the login method in GateControl. If you use CON10ER from a public address, it also proposes an **IP allow list** with exactly that address.
4. **Non-HTTP gets a TCP port.** MQTT (1883/8883), mail (25, 465, 587, 993), SSH or game servers (e.g. Minecraft 25565) run as TCP routes. If the service speaks TLS itself, GateControl forwards the connection as it is. If it only speaks plain text (such as MQTT on 1883), CON10ER proposes **TLS by GateControl**: devices connect encrypted on 8883, GateControl passes plain text to the service.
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

One DNS record is enough: `cloud.example.de` A to the IP of GateControl.

### Shop with API and admin {#shop}

`web` (nginx, port 443 published), `api`, `adminer`, `db` (postgres), `redis`, `worker`.

| Service | Reachable as | Address |
|---|---|---|
| web | main domain | `https://shop.example.de` |
| api | subdomain | `https://api.shop.example.de` |
| adminer | subdomain, route login | `https://admin.shop.example.de` |
| db, redis, worker | internal only | – |

Because two names are below `shop.example.de`, CON10ER proposes a **wildcard record**: `shop.example.de` and `*.shop.example.de`, both as A (and AAAA) to GateControl's IP. GateControl obtains the certificates per name via HTTP-01 (see [Certificates](hb:gatecontrol/zertifikate)).

### MQTT broker {#mqtt}

`mqtt` (eclipse-mosquitto) gets a TCP port: `mqtt.shop.example.de:8883`. Devices connect with MQTT over TLS directly to the broker; GateControl passes the connection through. A TCP port counts for all hosts together; if 8883 is taken, pick another port with **adjust**.

## Entrance: GateControl or CON10ER Edge {#eingang}

What the wizard shows depends on the entrance (Domains › Entrance). With **CON10ER Edge** the DNS records point to the IP of this server (or the tenant's own IP), there is no gateway field, only the **Host**, and CON10ER Edge gets the certificates itself: “Certificates: CON10ER Edge (HTTP-01 per hostname, wildcard by DNS-01 with Pro)”. With **GateControl** everything points to GateControl and the gateway of the host. With **no entrance** set up yet the routes are only stored; the services stay internal until you choose an entrance.

After the **first deploy** of a stack without a domain, CON10ER offers **Set up domains** right in the stack; it opens this wizard.

## Additional names and redirect {#zusatznamen}

A service with the main domain or a subdomain can get more hostnames, e.g. `www.con10er.com` and `con10er.de` next to `con10er.com`. Enter them in the wizard in the **Services** step under **Additional names** (separated by commas) or in the route under **Additional names**.

- With **redirect to … (301)** (the default) the additional names answer with a permanent redirect to the main name; path and parameters are kept (`https://www.con10er.com/pricing` → `https://con10er.com/pricing`).
- Without redirect the additional names serve the same as the main name, path routes included.

Every additional name gets its own certificate (HTTP-01) and needs its own DNS record pointing to the same server; the wizard lists those records too. An additional name must not already be the hostname or an additional name of another route. Only **CON10ER Edge** serves additional names; with GateControl only the main name answers (the route then shows a hint).

## Path or subdomain? {#pfad-oder-subdomain}

- A **subdomain** (`api.shop.example.de`) is almost always the better choice: the application gets requests exactly as it expects them, cookies and redirects work without changes.
- A **path** (`shop.example.de/api`) saves a DNS name. By default GateControl forwards the path unchanged, so the application has to answer under `/api` (many APIs do). If it does not, tick **strip prefix** for the service; then `/api/x` arrives as `/x`. Applications that assume they live at `/` need a setting such as “base URL”.

## Why databases stay internal {#datenbanken}

A database on the internet is one of the most common ways in: scanners try default passwords and known flaws on ports 5432, 3306 or 27017 around the clock. The application reaches the database without a host port through the network of the project, under the name of the service (`db:5432`). That is why CON10ER removes the host port and warns you in the preview: “Anyone who used port 5432 directly needs an SSH tunnel afterwards”.

If you need access from your computer, use an SSH tunnel:

```bash
ssh -L 5432:localhost:5432 you@server   # if the port is published on 127.0.0.1
```

Ports published only on `127.0.0.1` (`127.0.0.1:5432:5432`) stay: they are not reachable from outside anyway.

## What changes in compose.yaml {#compose}

CON10ER removes the entries under `ports` of the services that now run through GateControl or stay internal. Comments and order stay. This creates a new revision; the **History** tab shows the difference and lets you roll back. UDP ports and ports on `127.0.0.1` stay, and so do ports a service needs over UDP and TCP at once (such as TURN, DNS, SIP). The gateway cannot reach services with `network_mode: host` in the project network; they stay as they are.

The gateway joins the network of the project (usually `<stack>_default`). Only services whose ports go away are recreated; the others keep running.

## When the services change {#nachziehen}

If a service is added or removed, the **Domains** tab shows a notice. **Propose again** gives you the proposal for the current state; check it and apply it. Routes of services that no longer exist are removed.

## Take over existing routes {#bestehende-routen}

If a service of the stack already has a route – created under **Domains › Routes** or with the routes API (`POST /proxy/routes`) –, the stack list shows its hostname as the domain (e.g. `support.example.com +5` with five aliases), and the **Domains** tab shows these routes as the current state: hostname, aliases, target, DNS and certificate. The domain field is filled in instead of empty.

As long as the routes are not saved as the stack’s domain, **Take over existing route** does that. CON10ER saves the decision from the routes (domain = hostname of the main route, kind, port, aliases and redirect per service) and leaves everything else as it is: no new route, no new certificate, no change to compose.yaml, all host ports stay. If you apply the domain afterwards, CON10ER builds exactly the same routes. Settings the domain wizard does not know (HTTPS redirect, HSTS, upload limit, WAF, login method, rate limit) are kept when applying, too.

If the routes do not form one domain – for example two hostnames of different domains or two routes for the same service –, the tab names the reason; then set up the domain as usual. If you type a different domain, the tab warns that applying replaces the existing routes or adds new ones next to them. The assistant uses the tool `domains_adopt`, the REST API `POST /stacks/{stackId}/domains/adopt`.

## With the assistant, over MCP and the REST API {#assistent}

The AI assistant uses the same tools: `domains_propose` reads the proposal, `domains_apply` becomes a plan with single steps (routes, host ports in a new revision, certificates, a test of all addresses with rollback on failure). If DNS records are missing, a **DU step** comes first: you set the records at your provider, CON10ER keeps checking and continues by itself once they are visible. There is no DU step when CON10ER can set the records itself: if the domain lies in a zone with a provider API token (**Domains › DNS & certificates**), the step `domains_dns` sets them through the token – in the “Assign domain” wizard this is **Set now**. If CON10ER is the zone’s DNS server, the records appear with the routes automatically. With **Backup before changes** in the rules, a backup of the stack is added.

Over the REST API:

```http
POST /api/v1/stacks/{stackId}/domains/proposal   {"domain": "shop.example.de"}
POST /api/v1/stacks/{stackId}/domains            {"domain": "shop.example.de", "apply": "plan"}
```

With `"apply": "plan"` nothing changes right away; an approval request is created. Assistant accounts can only work this way.

## Swarm and Kubernetes {#swarm}

The wizard **Assign domain** exists for Compose stacks on Docker and Podman. For swarm stacks and Kubernetes you create routes under **Domains**: the project is the stack or the namespace, the service is the service of the stack or the Kubernetes service. For Kubernetes this also works right on the page **Services & Ingress** with **Assign domain**. What each platform needs for it (attachable overlay networks, the Edge agent in `con10er-system`) is in [Platforms and entrance](hb:hosts/plattformen).

## Troubleshooting {#fehlersuche}

**DNS “points elsewhere”**: the name resolves to another IP. Check A and AAAA at your provider. An old AAAA record pointing to another server is the most common cause: browsers then use IPv6 and end up elsewhere.

**DNS “missing”**: the record is not there yet or not yet distributed. New records are usually visible after a few minutes; with a long TTL of old records it can take hours.

**“no gateway”**: the host has no gateway yet. Set it up under **Domains › GateControl** (see [Gateway per host](hb:gatecontrol/gateway)). Until then the routes stay stored, but the services stay internal.

**Certificate stays at “being issued”**: for HTTP-01, port 80 must be reachable from outside and the DNS record must be right. More under [Problems and conflicts](hb:gatecontrol/probleme).

**502 Bad Gateway**: the gateway does not reach the service. Is the container running? Is the port right (**Address** column, **adjust**)? If the service speaks HTTPS instead of HTTP, CON10ER detects that on port 443 or 8443.

**404 from GateControl**: no name matches. Check the spelling of the domain and whether the route is listed in the overview under **Domains**.

**Conflict in GateControl**: the hostname or TCP port (such as 8883) is already taken in GateControl, usually by a manual route. The summary of **Assign domain** shows this beforehand. Pick another name or port with **adjust** (see [Conflicts](hb:gatecontrol/probleme#konflikt)).

**“Domain proposal not applied”**: the stack has no domain yet, or you changed something that is not applied yet.
