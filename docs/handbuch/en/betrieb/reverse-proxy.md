---
title: Reverse proxy
summary: Put CON10ER behind Caddy, nginx or Traefik. The proxy handles HTTPS and must pass WebSockets through.
order: 30
related: [betrieb/https, betrieb/konfiguration, betrieb/haertung]
keywords: [reverse proxy, caddy, nginx, traefik, websocket, x-forwarded-for, https, trusted proxies]
updated: 0.2.0
---

For access from outside, a **reverse proxy** belongs in front of CON10ER. It takes care of the certificate and HTTPS. CON10ER does not ship one: Caddy, nginx or Traefik are examples of your own. For the domains of your projects there is [GateControl](hb:gatecontrol/anbinden).

## What the proxy must do {#anforderungen}

- **HTTPS** with a valid certificate.
- Pass **WebSockets** through: for live logs, terminals and the agents.
- **Long connections** (at least an hour) for terminals and agents.
- **Large uploads** for the file browser (up to 512 MiB by default).
- Set `X-Forwarded-For` and `X-Forwarded-Proto` and keep the `Host` unchanged.

## Caddy {#caddy}

```text Caddyfile
con10er.example.com {
	reverse_proxy con10er:8080 {
		flush_interval -1
	}
	request_body {
		max_size 520MB
	}
}
```

Caddy gets the certificate automatically and passes WebSockets through by itself. Examples for nginx and Traefik are in [docs/reverse-proxy.md](https://github.com/CallMeTechie/CON10ER/blob/main/docs/reverse-proxy.md).

## Configure CON10ER {#con10er}

```bash .env
CON10ER_PUBLIC_URL=https://con10er.example.com
CON10ER_TRUSTED_PROXIES=172.18.0.0/16
CON10ER_COOKIE_SECURE=true
```

Keep `CON10ER_TRUSTED_PROXIES` as narrow as possible. Make port 8080 reachable for the proxy only, for example with `127.0.0.1:8080:8080`.
