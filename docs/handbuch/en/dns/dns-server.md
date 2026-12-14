---
title: CON10ER as DNS server
summary: Step by step, delegate a subdomain to CON10ER – port 53, Docker, records at the provider, live check, test, records of the zone and DNS-01.
order: 40
related: [dns/delegation, dns/zweiter-nameserver, dns/probleme]
open_in: /domains/dns/new
open_in_label: Set up DNS
keywords: [name server, authoritative, port 53, delegation, ns, glue, docker, net_bind_service, rfc 2136, tsig, dns-01, serial]
updated: 0.3.0
---

CON10ER ships its own **authoritative** DNS server. It only answers your zones, never resolves foreign names (no open resolver) and limits its answers so nobody can abuse it for attacks. The wizard **Set up DNS** guides you in six steps. [Open in CON10ER: Set up DNS](app:/domains/dns/new)

## Prerequisites {#voraussetzungen}

- A domain you own, at a provider that allows **NS records for subdomains** (almost all do).
- A server with a **public IP**, ideally fixed. Behind DS-Lite or CGNAT this way does not work.
- **Port 53** reachable over **UDP and TCP** from outside.
- The permission `dns:manage`.

## Opening port 53 {#port-53}

By default the DNS server listens on port 53 (`CON10ER_DNS_LISTEN=:53`) as soon as there is a zone CON10ER is in charge of. UDP is needed for normal queries, TCP for large answers and zone transfers. Open both in every firewall, for example with `ufw`:

```bash On the server as root
ufw allow 53/udp
ufw allow 53/tcp
```

If you also use a firewall of your provider (e.g. Hetzner Cloud Firewall), open 53 UDP and TCP inbound there too. On many Linux systems `systemd-resolved` occupies `127.0.0.53:53` – that does no harm as long as CON10ER can listen on the public address or on `:53`. If the port cannot be opened, step 3 shows why.

## In Docker {#docker}

If CON10ER runs in a container, publish port 53 for both protocols. A process may only open ports below 1024 with the capability `NET_BIND_SERVICE`; in the official image the server does not run as root, so you grant it:

```yaml docker-compose.yml
services:
  con10er:
    ports:
      - "53:53/udp"
      - "53:53/tcp"
    cap_add:
      - NET_BIND_SERVICE
```

Alternatively let CON10ER listen on a high port (`CON10ER_DNS_LISTEN=:5353`) and publish `"53:5353/udp"` and `"53:5353/tcp"`. You switch the DNS server off completely with `CON10ER_DNS=off`.

## Steps 1 and 2: way and zone {#zone}

Choose **CON10ER as DNS server** and then the zone. We recommend a subdomain such as `apps.example.de`; see [Why a subdomain?](hb:dns/delegation#subdomain). With **Next: check prerequisites** CON10ER creates the zone (still in the state “setup in progress”) and stores the server's public IP as the address of `ns1.apps.example.de`.

## Step 3: checking the prerequisites {#pruefung}

CON10ER checks every 10 seconds:

- **Public IP found:** by asking Cloudflare and Google which address the server appears with on the internet. If that IP is not on a network interface of the server, it is behind NAT or in a container network – then port 53 must be forwarded.
- **Port 53 is free:** the DNS server listens.
- **Port 53/UDP and /TCP reachable from outside:** before the delegation, CON10ER can only ask itself via its public IP. That uncovers many firewall problems but is no proof that the internet reaches the server (some routers route such queries differently). As soon as the delegation is in place, CON10ER checks for real from outside: it serves a one-off test name and lets `1.1.1.1` and `8.8.8.8` resolve it. For TCP the answer is deliberately larger than a UDP packet, so the resolvers have to switch to TCP.

> [!NOTE]
> If the test via the own IP fails although the firewall is open (common with home routers without “NAT loopback”), you can go on with **Continue anyway**. The real check follows in steps 4 and 6.

## Step 4: entering it at the provider {#anbieter}

At the provider that hosts `example.de`, enter the records shown – with TTL 300:

```text In the zone example.de
apps        NS    ns1.apps.example.de.
ns1.apps    A     203.0.113.10
ns1.apps    AAAA  2001:db8:10::10
```

The wizard shows instructions for Hetzner, INWX, IONOS, Cloudflare, Strato and others. Two particularities:

- **Cloudflare:** set the A and AAAA records of `ns1.apps` to **DNS only** (grey cloud).
- **Strato:** NS records exist there for subdomains; create `apps` and `ns1.apps` as subdomains.

If the parent zone itself is set up in CON10ER with an API token (wildcard way), **Set via API** enters the delegation for you.

The **live check** asks `1.1.1.1`, `8.8.8.8`, `9.9.9.9`, OpenDNS and a name server of the parent zone every 30 seconds. Per record you see “visible at 3 of 5” and, if a resolver still holds an old answer, by when it expires at the latest. You can close the page: CON10ER keeps checking in the background and reports through your [notifications](hb:betrieb/benachrichtigungen) as soon as the delegation is visible.

## Steps 5 and 6: testing {#test}

The optional **second name server** is described in [Second name server](hb:dns/zweiter-nameserver). In the last step CON10ER queries the zone from outside like a foreign computer: SOA and NS through public resolvers, a project record, a test record and a zone transfer without key – which must be **refused**. With **Done** the zone is set up.

## Records of the zone {#eintraege}

In **Domains › DNS & certificates** the card of the zone shows all records:

- **From projects:** when a stack gets a domain under the zone (a route under **Domains**), CON10ER creates A and AAAA records itself and removes them again. They point to the host whose proxy serves the domain: to the public addresses stored on the host’s proxy card (or in the “Assign domain” wizard); without them, for hosts on this server to the zone’s addresses, for hosts with a TCP connection to their public IP. Hosts behind the agent need a stored address. If a host has a **tunnel**, every HTTP name becomes a CNAME to `<tunnel ID>.cfargotunnel.com` instead. That only works when the zone is at Cloudflare (as “proxied”); for a zone of CON10ER the overview shows a warning. Because CON10ER sets these records itself, assigning a domain under this zone has no “YOU: set DNS records” step.
- **Manual:** own records of type A, AAAA, CNAME, TXT or CAA, e.g. a CAA record `0 issue "letsencrypt.org"`.
- **Certificate:** short-lived `_acme-challenge` records for DNS-01; they disappear by themselves.

With every change CON10ER raises the **serial** (scheme YYYYMMDDnn) and notifies the second name server.

## Certificates via DNS-01 {#dns-01}

For wildcard certificates such as `*.apps.example.de`, CON10ER answers the DNS-01 challenge itself: the certificate management writes the TXT record via **RFC 2136** (dynamic updates), secured with the TSIG key `con10er-acme.<zone>`. The server accepts updates only with this key and only for TXT records under `_acme-challenge`. The proxy runs in its own container and has to reach the DNS server for that:

- **Proxy on this server** (host “local”): CON10ER sends the updates directly, without a detour through the internet. If CON10ER itself runs as a container in a network of its own, the proxy joins that network and uses the container name and the port of `CON10ER_DNS_LISTEN`; if CON10ER runs directly on the host (or in the host network), the proxy uses `host.docker.internal` (the host gateway). If the DNS server listens on `127.0.0.1` only, this does not work and the public address applies.
- **Proxy on another host:** via the zone’s public IP on port 53.
- With `CON10ER_DNS_ACME_NAMESERVER` (e.g. `172.18.0.1:53`) you fix the address for all hosts.

## With the AI assistant {#assistent}

The assistant can run the same flow in the chat, via MCP or the REST API: `dns_server_status` and `dns_check` check, `dns_zone_create` creates the zone. It plans the record at the provider as a step for you (“YOU”); the plan continues by itself as soon as the delegation is visible at the parent zone's name servers. Every change needs your approval. The tools are listed in [Tools and approvals](hb:assistent/freigaben).
