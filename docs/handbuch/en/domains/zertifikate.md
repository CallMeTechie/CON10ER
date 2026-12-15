---
title: Certificates by GateControl
summary: Every domain gets an HTTPS certificate automatically. GateControl obtains it from Let’s Encrypt via HTTP-01, one per hostname; CON10ER shows state and expiry.
order: 20
related: [domains/proxy, domains/probleme]
open_in: /domains/dns
open_in_label: DNS & certificates
keywords: [certificate, let's encrypt, acme, http-01, staging, renewal, expiry, gatecontrol]
updated: 0.3.0
questions: Where do the HTTPS certificates come from? | Are there wildcard certificates? | What if a certificate does not arrive?
---

## How certificates come about {#wie}

As soon as a route exists in GateControl, **GateControl** obtains the certificate for its hostname from Let’s Encrypt via **HTTP-01** and renews it in time. Precondition: the DNS record of the hostname points to the public IP of GateControl. Wildcard certificates and DNS-01 are not available for routes. [Open in CON10ER: DNS & certificates](app:/domains/dns)

## State in CON10ER {#status}

CON10ER regularly reads the state of the certificates from GateControl: **valid**, **being issued**, **expiring** (less than 20 days) or **failed** with GateControl's message. When a certificate expires soon or fails, CON10ER sends a notification.

## Requesting again {#erneuern}

Once you fixed the cause of an error (usually DNS), click **Issue again** at the certificate. CON10ER asks GateControl to try again at once. Let’s Encrypt limits the number of attempts; do not keep trying.

## ACME account {#konto}

The e-mail address and the staging environment of the ACME account are set in GateControl. CON10ER only shows them.
