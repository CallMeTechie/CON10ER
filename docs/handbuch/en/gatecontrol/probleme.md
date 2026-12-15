---
title: Problems and conflicts
summary: Gateway offline, conflict with a manual route, license used up, certificate does not come, error pages 404, 401 or 502: the most common problems with GateControl and what helps.
order: 50
related: [gatecontrol/anbinden, gatecontrol/gateway, gatecontrol/zertifikate]
open_in: /domains/gatecontrol
open_in_label: GateControl
keywords: [error, problem, gateway offline, conflict, manual route, port taken, conflict_domain, conflict_port, license_limit, license, certificate missing, rate limit, too many certificates, 502, 404, 401, 403, dns, firewall, mtls, sync, not taken over]
updated: 0.3.0
questions: The gateway is offline – what now? | Why does GateControl not take over my domain? | What does conflict mean? | Why do I get no certificate? | Why do I see 502 Bad Gateway?
---

## The gateway is offline {#gateway-offline}

GateControl no longer hears a heartbeat from the gateway of a host. In the overview the domains of this host say “gateway offline for … · route not reachable”. Check one by one:

1. Is the **host** connected in CON10ER, and is the container `con10er-gateway` running?
2. Does the host reach GateControl over **HTTPS**?
3. In **Direct** mode: is the port (default 8443) open in the firewall for the IP of GateControl, also in the firewall of your hoster?
4. In **Tunnel** mode: may the host go out to the WireGuard port of GateControl?

Under **Details** you start a **connection test**. With **Sync now** CON10ER sets up the gateway again. [Open in CON10ER: GateControl](app:/domains/gatecontrol)

## Conflict with a manual route {#konflikt}

If a hostname or TCP port exists in GateControl already, CON10ER does **not** create the route and overwrites nothing. That happens when you created the route by hand in GateControl before, or when another CON10ER installation uses it.

You see the conflict in three places:

- in the overview as a yellow row “Conflict: manual route in GateControl, not taken over”,
- on the tab **GateControl** under **Origin of the routes**,
- in the summary of **Assign domain**.

This is how you solve it:

- **View in GateControl**, delete the old route there and then **Sync now**, or
- **Choose another name** (for TCP: another port) for the route in CON10ER.

## License used up {#lizenz}

If your edition has no free HTTP routes, TCP routes or gateways left, GateControl refuses new ones. The route then shows `license_limit`. The card **License in GateControl** shows which value is full. Remove routes you no longer need or extend the edition.

If your edition lacks the WAF, GateControl still creates the route, just without WAF.

## The certificate does not come {#zertifikat}

- **DNS does not point to GateControl:** check with `dig +short your-domain` whether the public IP of GateControl comes out. An old AAAA record pointing to another server is a common reason.
- **Port 80 at GateControl not reachable:** HTTP-01 needs it on the GateControl server, not on your host.
- **Domain check of GateControl:** GateControl only creates a route when the hostname points to GateControl (or a check record `_gatecontrol-challenge` exists). If CON10ER itself is the DNS server of the zone, it answers this record automatically.

Once you have fixed the cause, click **Try again** at the route (see [Certificates](hb:gatecontrol/zertifikate#erneuern)).

## Limits of Let’s Encrypt {#rate-limits}

Let’s Encrypt limits how many certificates you may request, for example at most 5 identical certificates per week. The message then contains `too many certificates` or `rateLimited`. Wait until the limit has passed. For trying things out, switch GateControl to the staging environment.

## The page shows 404, 401 or 502 {#status-codes}

- **404:** there is no route for this hostname in GateControl. Is the route listed under **Domains**? Is it synced, or does it have a conflict?
- **401 or 403:** the **route login** or an **IP allow list** applies. That is intended if you switched them on.
- **502:** the gateway does not reach the container, or the gateway is offline. Is the container running? Is the port right? If the service speaks HTTPS instead of HTTP, switch on **Target speaks HTTPS**.

## The route is not synced {#abgleich}

If a route says “Not in GateControl yet”, a requirement is usually missing: there is no connection to GateControl, the host has **no gateway** yet, or the route lacks something (a path route needs a route without path for the same hostname). The message at the route says what is missing.
