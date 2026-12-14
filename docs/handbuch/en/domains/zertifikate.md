---
title: Certificates with Let’s Encrypt
summary: Every domain automatically gets an HTTPS certificate. HTTP-01 is enough for most cases; DNS-01 is needed for wildcards and hosts without an open port 80.
order: 20
related: [domains/proxy, domains/probleme]
open_in: /domains/dns
open_in_label: DNS & certificates
keywords: [certificate, let's encrypt, acme, http-01, dns-01, wildcard, staging, renewal, expiry, cloudflare, hetzner, inwx, ionos, desec, rfc2136, api token]
updated: 0.3.0
questions: Where do the HTTPS certificates come from? | What is the difference between HTTP-01 and DNS-01? | How do I get a wildcard certificate?
---

## How certificates are issued {#ablauf}

As soon as a domain exists, the proxy asks **Let’s Encrypt** for a certificate. Let’s Encrypt first checks that the domain really belongs to you. There are two ways to do that, the **challenges**. A certificate is valid for 90 days; the proxy renews it **30 days before expiry** by itself.

You find the settings under **Domains → DNS & certificates** in the **Let’s Encrypt (ACME)** box. [Open in CON10ER: DNS & certificates](app:/domains/dns)

- **E-mail:** Let’s Encrypt writes there if a certificate is about to expire. Optional, but recommended.
- **Default challenge:** HTTP-01 or DNS-01, see below.
- **Staging environment:** for trying things out. The certificates are not trusted then, but you do not hit the limits of Let’s Encrypt.

## HTTP-01: the simple way {#http-01}

Let’s Encrypt fetches a file under `http://your-domain/.well-known/acme-challenge/…` that the proxy provides.

Requirements:

- The DNS record of the domain points to this host.
- **Port 80 is reachable from outside.** Even if all visitors use HTTPS: without port 80, HTTP-01 fails. Check firewall and router.

Wildcard certificates such as `*.example.de` do not work with HTTP-01.

## DNS-01: wildcards and closed ports {#dns-01}

Here the proxy briefly creates a TXT record `_acme-challenge.your-domain` in DNS for the check. For that it needs access to your DNS:

- through the **API of your DNS provider**: Cloudflare, Hetzner, INWX, IONOS or deSEC, with an API token;
- or through **RFC 2136** (dynamic DNS updates with a TSIG key) to CON10ER’s built-in DNS server.

You set up both as a **zone**:

1. Open **DNS & certificates** and click **Set up zone (guided)**.
2. **Wildcard at the DNS provider:** choose the provider, enter the API token and keep **Certificates via DNS-01 through the API** switched on. CON10ER stores the token encrypted and never shows it again. See [Wildcard at the provider](hb:dns/wildcard).
3. **CON10ER as DNS server:** no token needed, the proxy writes the challenge records with the zone’s TSIG key straight into the built-in DNS server. See [CON10ER as DNS server](hb:dns/dns-server#dns-01).
4. Choose **DNS-01** for single domains or set the **default challenge** to DNS-01.

The zone also covers all subdomains. For other providers or a third-party RFC 2136 server, add the credentials through the API (`PUT /proxy/dns-providers`) or the AI assistant.

Per host, the proxy can use only **one** credential per provider. If you have two zones at the same provider with different tokens, use one token that may access both zones.

## Wildcard certificates {#wildcard}

A wildcard certificate such as `*.shop.example.de` covers all names one level below: `api.shop.example.de`, `admin.shop.example.de` and so on. This saves requests to Let’s Encrypt and does not reveal hostnames in public certificate logs.

When adding a domain, enter for example `*.shop.example.de` under **Wildcard certificate** and choose **DNS-01**. Further domains below it use the same certificate automatically.

## Status, warnings and reissuing {#status}

In the **overview**, the **Certificate** column shows for each domain:

- **valid** with the expiry date or “Wildcard”;
- **expires in … days** if renewal has not worked so far;
- **failed** with the message from Let’s Encrypt;
- **missing** while the certificate is being requested.

If issuing fails or a certificate is about to expire, CON10ER sends a **notification** (events `certificate.failed` and `certificate.expiring`) if you have a rule for it.

**Reissue** in the list of certificates makes the proxy drop a certificate and fetch a new one right away. It restarts briefly for that. Use it sparingly: Let’s Encrypt only allows a few identical certificates per week.
