---
title: Troubleshooting
summary: Records not visible, TTL and caching, port 53 blocked, missing glue, DNSSEC, the two-name-server rule and token errors – causes and fixes.
order: 70
related: [dns/delegation, dns/dns-server, dns/wildcard]
open_in: /domains/dns
open_in_label: Domains › DNS & certificates
keywords: [error, not visible, ttl, cache, port 53, firewall, timeout, servfail, dnssec, ds, glue, token, nat, refused]
updated: 0.3.0
---

## Records are not visible {#nicht-sichtbar}

- **Typos:** check name and value carefully. Many providers append the zone name themselves; entering `apps.example.de` as name creates `apps.example.de.example.de`. Enter just `apps`.
- **Wrong zone:** the record must be in the zone of the parent domain, for `apps.example.de` that is `example.de`.
- **Visible at some resolvers only:** that is normal while old answers are cached (see next section).
- With [dns_check](hb:dns/dns-server#assistent) or the live check you see what every resolver answers.

## TTL and caching {#ttl}

Resolvers keep answers as long as the TTL, negative ones (“does not exist”) too. If a resolver asked before your change, it sees the new record only after expiry. The live check names the time by which all of them see it at the latest. Lower TTLs to 300 seconds before a switch. You clear your own computer's cache e.g. with `resolvectl flush-caches` (Linux) or `ipconfig /flushdns` (Windows).

## Port 53 blocked {#port-53}

If step 3 shows “blocked” or “timeout”:

1. Firewall on the server: `ufw status` or `iptables -L -n`; 53/udp and 53/tcp must be open.
2. Open the provider's firewall (cloud firewall, security group) as well.
3. In a container: port published (`-p 53:53/udp -p 53:53/tcp`) and `NET_BIND_SERVICE` set? See [In Docker](hb:dns/dns-server#docker).
4. If another service (e.g. dnsmasq, another BIND) already listens on port 53, CON10ER cannot start; the message says “address already in use”.
5. Home router: forward port 53 to the server. Some routers answer port 53 themselves or have no NAT loopback – then the test via the own IP fails although it works from outside.

## UDP works, TCP does not {#udp-tcp}

Some firewalls only let UDP through for port 53. Large answers (many records, long TXT records, zone transfer) need TCP, though. Open 53/tcp; the check through public resolvers deliberately uses a large answer for it.

## Missing glue {#glue}

If the NS record is visible but `ns1.apps.example.de` does not resolve, the A/AAAA records (glue) are missing in the parent zone. Without them, resolvers cannot find the name server. See [Glue records](hb:dns/delegation#glue).

## DNSSEC {#dnssec}

If your domain is signed with **DNSSEC**, a delegated subdomain is no problem as long as you create **no DS record** for `apps.example.de`: the subdomain is then simply unsigned. CON10ER does not sign its zones at the moment. If an old DS record exists for the subdomain, remove it, otherwise validating resolvers (e.g. `1.1.1.1`, `8.8.8.8`) reject the answers with SERVFAIL.

## The two-name-server rule {#zwei-nameserver}

Registries such as DENIC check, when the name servers of a **whole domain** change, that at least two name servers in different networks answer. With CON10ER alone the registry refuses the change. The rule does not apply to a delegated **subdomain**. That is why we recommend the subdomain and a [second name server](hb:dns/zweiter-nameserver).

## Token errors {#token}

- **“Token invalid or without rights”:** create the token again, grant DNS edit rights, limit it to the right zone.
- **“Zone is not visible with this token”:** the token belongs to another account or project (Hetzner: project), or the domain is named differently there.
- **INWX with a second factor:** create an API user without 2FA.

## NAT and containers {#nat}

“NAT or container network” in step 3 means the public IP is not on a network interface CON10ER can see. In a container that is normal; then the port must be published. Behind a router you must forward port 53 (UDP and TCP). Without a public IPv4 (DS-Lite, CGNAT), the wildcard way remains; the records point to GateControl anyway, and the host uses the gateway in tunnel mode.
