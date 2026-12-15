---
title: When something does not work
summary: Gateway offline, conflict in GateControl, certificate does not arrive, Let’s Encrypt limits: the most common problems with domains and what helps.
order: 40
related: [domains/proxy, domains/zertifikate]
open_in: /domains/proxy
open_in_label: GateControl
keywords: [error, gateway offline, conflict, certificate missing, rate limit, too many certificates, 502, 404, 403, dns, firewall, mtls]
updated: 0.3.0
questions: The gateway is offline – what now? | Why does GateControl not take over my domain? | Why do I get no certificate?
---

## The gateway is offline {#gateway-offline}

GateControl no longer hears a heartbeat from the gateway of a host. Check that the host is connected and the container `con10er-gateway` runs. In **direct** mode the mTLS port (default 8443) must be open for GateControl's IP; in **tunnel** mode the host must reach GateControl via HTTPS and WireGuard. **Sync now** sets the gateway up again.

## Conflict in GateControl {#konflikt}

If a hostname or TCP port already exists in GateControl (manually or from another installation), GateControl does not take the route over. CON10ER shows the conflict with a link into GateControl. Remove the old route there or choose another name.

## The certificate does not arrive {#zertifikat}

- **DNS does not point to GateControl:** check with `dig +short your-domain` that the public IP of GateControl comes out.
- **Port 80 of GateControl not reachable:** HTTP-01 needs it on the GateControl server.
- **License limit:** GateControl reports `license_limit` when the routes or gateways of the edition are used up.

Once you fixed the cause, click **Issue again** at the certificate.

## Let’s Encrypt limits {#rate-limits}

Let’s Encrypt limits how many certificates you may request, for example at most 5 identical certificates per week. The message then contains `too many certificates` or `rateLimited`. Wait until the limit has passed and use GateControl's staging environment for experiments.

## The page shows 404, 403 or 502 {#status-codes}

- **404:** There is no route for this hostname in GateControl. Check the sync of the route.
- **401 or 403:** The route login or the IP allow list applies.
- **502:** The gateway does not reach the target container, or it speaks HTTPS: switch on **Target speaks HTTPS**.
