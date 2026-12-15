---
title: Creating domains by hand
summary: Create a single domain, a path route or a TCP route, with TLS by GateControl, WAF and route login. For whole projects “Assign domain” is quicker.
order: 20
related: [domains/projekt, gatecontrol/anbinden, gatecontrol/zertifikate]
open_in: /domains
open_in_label: Domains
keywords: [domain, route, hostname, path, path route, tcp, tcp route, entry port, tls, tls by gatecontrol, waf, route login, ip allow list, hsts, target speaks https, upload, conflict, sync]
updated: 0.3.0
questions: How do I create a single domain? | How do I make a service without HTTP reachable? | How do I protect a page with a login? | What does “TLS by GateControl” mean?
---

## Creating a domain {#domain}

1. Open **Domains** and click **+ Add domain**. [Open in CON10ER: Domains](app:/domains)
2. Choose the **host** the service runs on, and the kind **HTTP**.
3. Enter the **hostname**, for example `wiki.example.de`. Optionally add a **path**, such as `/api`.
4. Choose project, service and the port **inside the container**. Or choose the **CON10ER interface** as target.
5. Save. CON10ER syncs the route with GateControl right away.

The DNS record of the domain points to the public IP of **GateControl**, not to the one of the host. If the host has no gateway yet, the route stays stored and becomes public once you set one up (see [Gateway per host](hb:gatecontrol/gateway)).

A **path route** (`shop.example.de/api`) needs a route without path for the same hostname on the same host. GateControl picks the longest matching path. Normally the service receives the path as it is (`/api/customers`). If it expects requests without the prefix, switch on **Remove the prefix before forwarding**: then `/api/customers` arrives as `/customers`.

## Services without HTTP (TCP) {#tcp}

For services without HTTP, such as MQTT, SSH for Git or game servers, you create a **TCP route** with an **entry port**. An entry port applies to all hosts together and belongs to exactly one route. The ports 22, 80, 443 and 51820 belong to GateControl.

For **TLS** you have two options:

- **Without TLS** GateControl forwards the connection as it is. If the service speaks TLS itself (for example MQTT on 8883 with its own certificate), that is right.
- **TLS by GateControl** ends the encryption at GateControl, with its own certificate for the hostname, and forwards plain text to the service. Then the service needs no certificate. This needs contract V0.2 of GateControl.

## Protection per route {#schutz}

In the route dialog you find under **Protection**:

- **Route login (GateControl):** a login of GateControl stands in front of the page. You set the login method (password, e-mail code or TOTP) in GateControl.
- **WAF (GateControl):** the web application firewall filters attacks. This only works if your edition includes the WAF.
- **IP allow list:** only these addresses or networks may connect, for example `198.51.100.0/24`.

Further protection such as geo filter, rate limit or bot blocker you set in GateControl. The link **Set protection in GateControl** leads straight to the route. The dialog shows what is active there.

You set the defaults for new routes (HTTPS redirect, HSTS, WAF) on the tab **GateControl** (see [Connecting GateControl](hb:gatecontrol/anbinden#standards)).

## Sync and conflicts {#abgleich}

At the top of the route dialog you see whether GateControl took the route over. In the overview the column **Origin and note** shows “managed by CON10ER” for routes taken over. If the hostname or port exists in GateControl already, you see a **conflict** (see [Problems and conflicts](hb:gatecontrol/probleme#konflikt)).
