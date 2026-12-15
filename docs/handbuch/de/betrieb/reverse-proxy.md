---
title: Reverse-Proxy
summary: Stell CON10ER hinter Caddy, nginx oder Traefik. Der Proxy übernimmt HTTPS und muss WebSockets durchreichen.
order: 30
related: [betrieb/https, betrieb/konfiguration, betrieb/haertung]
keywords: [reverse proxy, caddy, nginx, traefik, websocket, x-forwarded-for, https, trusted proxies]
updated: 0.2.0
---

Für den Zugriff von außen gehört ein **Reverse-Proxy** vor CON10ER. Er kümmert sich um das Zertifikat und HTTPS. CON10ER liefert keinen mit: Caddy, nginx oder Traefik sind Beispiele für deinen eigenen. Für die Domains deiner Projekte gibt es [GateControl](hb:gatecontrol/anbinden).

## Was der Proxy können muss {#anforderungen}

- **HTTPS** mit gültigem Zertifikat.
- **WebSockets** durchreichen: für Live-Logs, Terminals und die Agenten.
- **Lange Verbindungen** (mindestens eine Stunde) für Terminals und Agenten.
- **Große Uploads** für den Datei-Browser (Standard bis 512 MiB).
- `X-Forwarded-For` und `X-Forwarded-Proto` setzen und den `Host` unverändert lassen.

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

Caddy holt das Zertifikat automatisch und reicht WebSockets selbst durch. Beispiele für nginx und Traefik stehen in [docs/reverse-proxy.md](https://github.com/CallMeTechie/CON10ER/blob/main/docs/reverse-proxy.md).

## CON10ER einstellen {#con10er}

```bash .env
CON10ER_PUBLIC_URL=https://con10er.example.com
CON10ER_TRUSTED_PROXIES=172.18.0.0/16
CON10ER_COOKIE_SECURE=true
```

Fasse `CON10ER_TRUSTED_PROXIES` so eng wie möglich. Mach Port 8080 nur für den Proxy erreichbar, etwa mit `127.0.0.1:8080:8080`.
