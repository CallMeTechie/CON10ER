---
title: The built-in proxy
summary: One proxy per host accepts ports 80 and 443 and forwards every domain to the right container, without the containers needing ports of their own.
order: 10
related: [domains/zertifikate, domains/oberflaeche, domains/probleme]
open_in: /domains/proxy
open_in_label: Proxy
keywords: [proxy, reverse proxy, traefik, domain, hostname, route, port 80, port 443, basic auth, ip allow list, hsts, redirect, access log, tcp, sni]
updated: 0.3.0
questions: How do I make a container reachable under a domain? | Do my containers still need ports on the host? | How do I protect a site with a password?
---

## What the proxy does {#was}

Without a proxy, every container that should be reachable from outside gets its own port on the host, such as `8080` or `3000`. That gets confusing, and every application has to handle HTTPS itself.

With the **built-in proxy**, exactly one program runs on each host and accepts ports **80** (HTTP) and **443** (HTTPS). It looks at the domain in the browser and hands the request to the matching container. The containers need **no ports on the host**: the proxy joins the networks of the projects and talks to the containers there directly.

CON10ER sets up the proxy for you and keeps it current. Under the hood it is **Traefik** in a fixed, verified version. You do not need to know Traefik: you configure everything in CON10ER. [Open in CON10ER: Proxy](app:/domains/proxy)

## Set up the proxy on a host {#einrichten}

1. Open **Domains → Proxy**. Each host has a card.
2. On a host without a proxy, click **Set up proxy**.
3. Keep ports **80** and **443**, unless another web server already runs there.
4. Save. After a few seconds the card shows **Running**.

If you add a domain on a host without a proxy, CON10ER starts it automatically with 80 and 443.

The proxy runs as container `con10er-proxy` with the volume `con10er-proxy-data` (which also holds the certificates). It gets **no** access to the Docker socket. CON10ER writes its configuration over the Docker connection it already has to the host; this works the same over the agent and over Docker TCP. Podman works like Docker.

On a **swarm**, the proxy runs as a service with one instance on the manager CON10ER is connected to. The swarm publishes the ports through its ingress network, i.e. on all nodes. Kubernetes has no built-in proxy; an ingress does that job there.

## Add a domain {#domain}

1. Open **Domains** and click **+ Add domain**. [Open in CON10ER: Domains](app:/domains)
2. Choose the **proxy host**, i.e. the host the container runs on.
3. Enter the **hostname**, for example `shop.example.de`. Optionally a **path** such as `/api` if only part of the site belongs to this container.
4. As **target**, choose the project (the stack), the service and the port **inside the container**, for example `web` and `8080`.
5. Save. The proxy picks up the change after a few seconds, without a restart.

For the domain to be reachable from the internet, its DNS record must point to the public IP of the host. The DNS chapter explains how.

If the service is not running, the proxy answers **503** and the overview shows “target not running”. When the container starts again, the proxy finds it by itself.

## Non-HTTP services (TCP) {#tcp}

For services that do not speak HTTP, for example MQTT, a database or SSH for Git, add a **TCP route**. It gets its own **entry port** on the host, such as `8883`.

- **With TLS:** the proxy decrypts the connection with a certificate for the hostname and tells several services on the same port apart by name (SNI).
- **Without TLS** (for example SSH): the proxy passes the connection through unchanged. A port then belongs to exactly one route.

## Defaults and protection per route {#schutz}

Under **Defaults for all routes** you set what applies to every domain:

- **Redirect HTTP to HTTPS:** whoever opens `http://` lands permanently on `https://`. Validation requests from Let’s Encrypt are excepted.
- **HSTS:** the browser remembers for six months that the site only works over HTTPS.
- **Security headers:** protect against embedding in foreign sites and against wrongly detected file types.
- **Max. upload:** the proxy refuses larger requests (0 means unlimited).
- **Keep access logs:** how far back the log is shown.

Per domain you can also set:

- **Basic auth:** user and password before the site appears. CON10ER only stores a hash, encrypted.
- **IP allow list:** only certain addresses or networks such as `10.0.0.0/8` may connect, everyone else gets **403**.
- **Target speaks HTTPS:** when the container itself only offers HTTPS.

## Access log {#log}

At the bottom of the **Proxy** page, the **access log** runs live: time, status, domain, request, target and duration. With the filter you only see the requests of one project. The **Requests / min** number on each card counts the requests of the last minute.

The colours help reading: green means success, yellow a login is missing or the page does not exist, red an error or a blocked IP.
