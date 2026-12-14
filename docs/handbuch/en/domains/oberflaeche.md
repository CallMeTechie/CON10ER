---
title: CON10ER itself through the proxy
summary: The CON10ER interface under its own domain with a valid certificate, through the same proxy as your projects.
order: 30
related: [domains/proxy, domains/zertifikate, betrieb/https]
open_in: /domains
open_in_label: Domains
keywords: [con10er, interface, ui, domain, https, built-in tls, reverse proxy, public url]
updated: 0.3.0
questions: How do I reach CON10ER under my own domain? | Do I still need HTTPS in the server?
---

## Set up {#einrichten}

The proxy can also serve CON10ER itself, for example under `con10er.example.de`:

1. Add a domain and choose the host CON10ER runs on (usually **local**) as proxy host.
2. Choose **CON10ER interface** as target.
3. Set `CON10ER_PUBLIC_URL` to the new address, for example `https://con10er.example.de`, and restart the server. Agents and links in notifications use this address.

CON10ER finds out by itself how the proxy reaches the server: if CON10ER runs as a container, the proxy joins its network. If it runs directly on the host, the way goes through `host.docker.internal`; the server must then listen on an address reachable from containers (not only `127.0.0.1`). If that does not fit, set `CON10ER_PROXY_UI_UPSTREAM` to `host:port`.

Only the proxy on CON10ER’s own host can serve the interface, unless you set `CON10ER_PROXY_UI_UPSTREAM`.

## And HTTPS in the server? {#https-im-server}

CON10ER can also do HTTPS itself (see [HTTPS](hb:betrieb/https#eingebaut)). Both at the same time makes no sense: both want port 80 for Let’s Encrypt, and you would have two certificates for the same domain.

When the proxy serves the interface, **switch off HTTPS in the server** (Settings → HTTPS). The host’s card under **Proxy** shows a hint as long as both are on. The proxy talks to CON10ER internally over HTTP; to the outside everything is HTTPS.

Also add the proxy’s network to `CON10ER_TRUSTED_PROXIES` so that CON10ER sees the real IP of visitors (audit log, lockout after failed attempts).
