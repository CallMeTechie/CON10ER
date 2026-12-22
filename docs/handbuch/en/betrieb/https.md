---
title: HTTPS
summary: Why CON10ER needs HTTPS and how to set it up – directly in the server with your own certificate or ACME, or behind a reverse proxy.
order: 40
related: [betrieb/reverse-proxy, zugriff/zwei-faktor, betrieb/haertung]
keywords: [https, tls, certificate, lets encrypt, acme, 8443, secure, hsts, redirect, port 80, own certificate]
open_in: /settings/server/tls
open_in_label: Certificates & access
updated: 0.2.0
---

Without HTTPS, passwords, sessions and tokens travel the network in plain text. Passkeys only work over HTTPS with a host name.

## Through a reverse proxy {#proxy}

Without its own TLS settings CON10ER speaks HTTP. A reverse proxy such as Caddy gets the certificate from Let’s Encrypt automatically. How that works is described under [Reverse proxy](hb:betrieb/reverse-proxy).

As soon as a request arrives over HTTPS, CON10ER sets the `Strict-Transport-Security` header itself. Also set `CON10ER_COOKIE_SECURE=true`. Over HTTPS the sign-in cookies belong to exactly this host name (`__Host-`); a sign-in over HTTP does not count there.

## In your home network {#heimnetz}

HTTPS is worth it in your home network too, for example with your own domain and a DNS challenge or an internal certificate. Without HTTPS passkeys don't work.

## Directly in the server {#eingebaut}

CON10ER also speaks HTTPS itself, on port **8443** by default, and redirects HTTP. You set it up under **Settings › Server › Certificates & access** (permission `settings:manage`). [Open in CON10ER: Certificates & access](app:/settings/server/tls)

1. Choose the **TLS mode**:
   - **ACME (Let’s Encrypt):** enter the domains and an e-mail address. The domains must point to the server in DNS, and port 80 must be reachable from outside (HTTP-01). **Check reachability of port 80** tests this beforehand. CON10ER renews the certificate itself 30 days before it expires; **Renew now** gets a new one right away.
   - **Own certificate:** upload PEM files (the key is stored encrypted) or give paths on the server; CON10ER picks up changed files without a restart.
   - **Off:** behind a reverse proxy that terminates TLS.
2. Under **Ports and redirect** set the HTTPS port and the HTTP port (for redirect and ACME). **Redirect HTTP to HTTPS** answers with `308`.
3. Save. CON10ER only restarts the HTTPS listeners; signed-in sessions stay. If a port can't be opened, everything stays as it was.

> [!WARNING]
> Only switch on **Send HSTS** once HTTPS works for good. Browsers remember it for a year.

In a container you publish the ports, for example `"443:8443"` and `"80:80"`. Agents always connect encrypted, independently of this. If you set the values with environment variables (`CON10ER_TLS_MODE` and others), the page only shows them; see [Configuration](hb:betrieb/konfiguration).

The AI assistant can change the settings too – as a high-risk plan that needs your approval.
