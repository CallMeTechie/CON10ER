---
title: HTTPS
summary: Why CON10ER needs HTTPS and how to set it up today with a reverse proxy. HTTPS directly in the server comes with version 0.2.0.
order: 40
related: [betrieb/reverse-proxy, zugriff/zwei-faktor, betrieb/haertung]
keywords: [https, tls, certificate, lets encrypt, acme, 8443, secure]
updated: 0.2.0
---

Without HTTPS, passwords, sessions and tokens travel the network in plain text. Passkeys only work over HTTPS with a host name.

## Today: through the reverse proxy {#proxy}

CON10ER itself speaks HTTP. A reverse proxy such as Caddy gets the certificate from Let’s Encrypt automatically. How that works is described under [Reverse proxy](hb:betrieb/reverse-proxy).

As soon as a request arrives over HTTPS, CON10ER sets the `Strict-Transport-Security` header itself. Also set `CON10ER_COOKIE_SECURE=true`.

## In your home network {#heimnetz}

HTTPS is worth it in your home network too, for example with your own domain and a DNS challenge or an internal certificate. Without HTTPS passkeys don't work.

## Coming soon: directly in the server {#eingebaut}

With version 0.2.0 the server can speak HTTPS itself, with its own certificate or automatically via ACME, and redirect HTTP. This section will be extended then.
