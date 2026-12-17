# Reverse-Proxy

CON10ER spricht selbst nur HTTP (`CON10ER_LISTEN`, Standard `:8080`). TLS, Zertifikate und – falls gewünscht –
zusätzliche Zugangsbeschränkungen übernimmt ein Reverse-Proxy davor.

## Anforderungen an den Proxy

| Punkt | Warum |
|---|---|
| **HTTPS** mit gültigem Zertifikat | Sitzungs-Cookies, WebAuthn/Passkeys und die Agent-Registrierung setzen eine vertrauenswürdige Verbindung voraus. |
| **WebSockets** durchreichen (`Upgrade`/`Connection`) | Live-Logs, Statistiken, Container- und Host-Terminal (`/api/v1/…/stream`, `…/exec`, `…/host-shell`) und der Agent-Tunnel (`/agent/v1/connect`). |
| **Lange Lesezeiten** (≥ 1 h) für WebSockets | Terminals und Agent-Tunnel sind langlebige Verbindungen. Der Agent baut abgebrochene Verbindungen selbst neu auf. |
| **Große Uploads** erlauben (≥ `CON10ER_FILES_MAX_UPLOAD`, Standard 512 MiB) und am besten nicht puffern | Datei-Browser. |
| `X-Forwarded-For` und `X-Forwarded-Proto` setzen | Client-IP für Ratenbegrenzung, Audit-Log und Sitzungsliste; Erkennung von HTTPS für Cookies und HSTS. |
| `Host` unverändert weitergeben | Herkunftsprüfung (CSRF/WebSocket-Origin) und WebAuthn. |

Auf der CON10ER-Seite dazu setzen:

```bash
CON10ER_PUBLIC_URL=https://con10er.example.com
CON10ER_TRUSTED_PROXIES=172.18.0.0/16   # Netz oder Adresse des Proxys
CON10ER_COOKIE_SECURE=true
```

`CON10ER_TRUSTED_PROXIES` so eng wie möglich fassen: Wer von dort aus Anfragen schickt, kann sich eine beliebige
Client-IP geben und die Ratenbegrenzung pro IP umgehen. Ohne diese Variable ignoriert CON10ER die Forwarded-Header
(sicherer Standard), sieht dann aber nur die Adresse des Proxys – alle Benutzer teilen sich eine Ratenbegrenzung.

Den Port 8080 des Servers nur für den Proxy erreichbar machen (mit `deploy/docker-compose.yml` bzw. dem
Installationsskript `CON10ER_BIND=127.0.0.1` in der `.env` bzw. `install.sh --local`, sonst z. B.
`ports: ["127.0.0.1:8080:8080"]`, oder ein gemeinsames Docker-Netz ohne veröffentlichten Port). Eine Firewall-Regel auf
dem Host genügt nicht: Docker veröffentlicht Ports an `ufw`/`firewalld` vorbei.

CON10ER setzt selbst `Strict-Transport-Security` (1 Jahr, ohne `includeSubDomains`), sobald eine Anfrage über HTTPS
kam, sowie CSP, `X-Frame-Options`, `Referrer-Policy` und weitere Sicherheits-Header. Der Proxy muss diese nicht
ergänzen und sollte sie nicht überschreiben.

## Caddy

```caddyfile
con10er.example.com {
	reverse_proxy con10er:8080 {
		# Caddy reicht WebSockets und X-Forwarded-* automatisch weiter.
		# Live-Logs und Downloads sofort weitergeben.
		flush_interval -1
	}
	request_body {
		max_size 520MB
	}
}
```

## nginx

```nginx
map $http_upgrade $connection_upgrade {
    default upgrade;
    ''      close;
}

server {
    listen 443 ssl;
    http2 on;
    server_name con10er.example.com;

    ssl_certificate     /etc/ssl/con10er/fullchain.pem;
    ssl_certificate_key /etc/ssl/con10er/privkey.pem;

    client_max_body_size 520m;

    location / {
        proxy_pass http://127.0.0.1:8080;
        proxy_http_version 1.1;
        proxy_set_header Host              $host;
        proxy_set_header X-Forwarded-For   $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header Upgrade           $http_upgrade;
        proxy_set_header Connection        $connection_upgrade;
        proxy_read_timeout  1h;
        proxy_send_timeout  1h;
        proxy_buffering         off;   # Live-Logs, Downloads
        proxy_request_buffering off;   # Uploads direkt durchreichen
    }
}

server {
    listen 80;
    server_name con10er.example.com;
    return 301 https://$host$request_uri;
}
```

Hinweis: `$proxy_add_x_forwarded_for` hängt an einen vom Client mitgeschickten Header an. CON10ER wertet die Kette
von rechts aus und überspringt nur vertrauenswürdige Proxys; gefälschte Einträge weiter links haben daher keine
Wirkung.

## Traefik (Docker-Labels)

```yaml
services:
  con10er:
    # … wie in deploy/docker-compose.yml, aber ohne "ports"
    environment:
      CON10ER_PUBLIC_URL: https://con10er.example.com
      CON10ER_TRUSTED_PROXIES: 172.18.0.0/16
      CON10ER_COOKIE_SECURE: "true"
    networks: [proxy]
    labels:
      traefik.enable: "true"
      traefik.http.routers.con10er.rule: Host(`con10er.example.com`)
      traefik.http.routers.con10er.entrypoints: websecure
      traefik.http.routers.con10er.tls.certresolver: letsencrypt
      traefik.http.services.con10er.loadbalancer.server.port: "8080"
```

Traefik reicht WebSockets und `X-Forwarded-*` standardmäßig weiter. Die Lesezeit der Entrypoints
(`entryPoints.websecure.transport.respondingTimeouts.readTimeout`) darf Uploads und Terminals nicht abbrechen; `0`
oder einige Stunden setzen.

## Agenten hinter dem Proxy

Agenten verbinden sich über `CON10ER_SERVER_URL` (= `CON10ER_PUBLIC_URL`) mit `POST /agent/v1/enroll` und
`GET /agent/v1/connect`. Der Proxy darf TLS beenden: Innerhalb der WebSocket-Verbindung läuft ein eigener, gegenseitig
geprüfter TLS-1.3-Handshake gegen die interne CA. Ein Proxy kann den Tunnel daher weder mitlesen noch sich als Agent
ausgeben. Ein Proxy, der Client-Zertifikate verlangt (mTLS am Proxy), ist für diese Pfade **nicht** nötig und stört
die Registrierung.

Sollen nur bestimmte Netze die Oberfläche erreichen, können `/api/`, `/` und `/hooks/` eingeschränkt und
`/agent/v1/` für die Agent-Netze offen gelassen werden. Git-Webhooks (`/hooks/git/…`) müssen für den Git-Host
erreichbar sein.

## Unter einem Unterpfad

Ein Betrieb unter einem Unterpfad (`https://example.com/con10er/`) wird nicht unterstützt; bitte einen eigenen
Hostnamen verwenden.
