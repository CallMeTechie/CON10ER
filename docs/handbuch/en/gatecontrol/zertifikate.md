---
title: Certificates by GateControl
summary: Every domain gets an HTTPS certificate automatically. GateControl obtains it from Let’s Encrypt by HTTP-01, one per hostname, and renews it. CON10ER shows state and expiry.
order: 40
related: [gatecontrol/anbinden, gatecontrol/probleme, dns/weg-waehlen]
open_in: /domains/dns
open_in_label: DNS & certificates
keywords: [certificate, let's encrypt, acme, http-01, staging, renewal, expiry, gatecontrol, wildcard, dns-01, tls, https]
updated: 0.3.0
questions: Where do the HTTPS certificates come from? | Are there wildcard certificates? | What if a certificate does not come? | Where do I set the ACME account?
---

## How certificates are made {#wie}

As soon as a route exists in GateControl, **GateControl** obtains the certificate for its hostname from Let’s Encrypt and renews it in time. It uses **HTTP-01**: Let’s Encrypt fetches a check address over port 80 at GateControl.

For this to work, the DNS record of the hostname must point to the public IP of **GateControl**, not to the host with the container. [Open in CON10ER: DNS & certificates](app:/domains/dns)

Your hosts need no certificate and no open port 80. That also applies to home servers in tunnel mode.

## One certificate per hostname {#pro-hostname}

Every hostname gets its own certificate, for example `shop.example.de` and `admin.shop.example.de`. There is no **wildcard certificate** (`*.shop.example.de`), and therefore no need for **DNS-01**. An API token at the DNS provider is only used to set and check the DNS records.

A wildcard **record** in DNS is still handy: it makes new subdomains point to GateControl right away. GateControl then gets the certificates one by one.

TCP routes only get a certificate when you switch on **TLS by GateControl** (see [Domains by hand](hb:domains/routen#tcp)). Otherwise GateControl forwards TCP as it is.

## State in CON10ER {#status}

CON10ER reads the state of the certificates from GateControl regularly:

- **valid**, with expiry date (“GateControl · until 12.03.2027”),
- **being issued**, while GateControl is still checking,
- **expiring**, when fewer than 20 days are left,
- **failed**, with the message of GateControl.

If a certificate expires soon or fails, CON10ER sends a notification. The card **Certificates** under **Domains › DNS & certificates** shows the ACME account, the number of certificates, the next renewal and problems. It is for display only; you change things in GateControl.

## Trying again {#erneuern}

Once you have fixed the cause of an error (usually DNS), open the route under **Domains** and click **Try again** at the certificate. CON10ER asks GateControl to try again right away. Let’s Encrypt limits the number of attempts, so do not try all the time.

## ACME account {#konto}

You set the e-mail address and the environment of the ACME account (**production**, or **staging** for tests) in GateControl. CON10ER only shows them and links there with **Change in GateControl**.
