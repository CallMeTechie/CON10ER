<p align="center"><img src="assets/brand/logo-tagline.svg" alt="CON10ER – Container management, simplified." width="520"></p>

# CON10ER

**Container management, simplified.**

CON10ER ist eine selbst gehostete Plattform zur Verwaltung von Docker-Hosts, Containern und Compose-Stacks –
vom Homelab bis zur professionellen Umgebung.

## Geplanter Funktionsumfang

- Container- und Compose-Stack-Verwaltung über mehrere Docker-Hosts (Agent mit ausgehender mTLS-Verbindung)
- Stack-Editor zum direkten Bearbeiten von Compose-YAML mit Prüfung, Diff und Rollback
- Git-Deployments mit Webhooks und Auto-Sync
- Container-Terminal und Live-Logs, optional abgesichertes Host-Terminal
- Datei- und Volume-Browser
- Schwachstellen-Scans mit Grype und Trivy
- Backups mit restic
- Zeitpläne und Job-Automatisierung
- Audit-Log mit Manipulationsschutz
- KI-Assistent über MCP, eingebauten Chat oder API – mit eigener Rolle, Freigaben nach Risiko und Not-Aus
- Anmeldung über lokale Benutzer, OIDC, LDAP, WebAuthn/Passkeys und TOTP, feingranulares RBAC

## Technik

Go (Server und Agent) · SvelteKit 3 / Svelte 5 · Tailwind 4 · SQLite oder PostgreSQL · OpenAPI

## Dokumentation

- [Konzept & Architektur](docs/konzept.md)
- [Marke & Designvorgaben](docs/brand.md)

## Status

Meilenstein **M1 (Erster Nutzen)**: lokale Benutzer mit Sitzungen und vier eingebauten Rollen, Audit-Log mit Hash-Kette,
lokaler Docker-Host, Container-Liste und -Aktionen, Live-Logs. Weitere Meilensteine siehe [Roadmap](docs/konzept.md#12-roadmap-meilensteine).

### Schnellstart

```bash
DOCKER_GID=$(stat -c %g /var/run/docker.sock) docker compose -f deploy/docker-compose.yml up -d
docker logs con10er 2>&1 | grep setup_token
```

Danach `http://localhost:8080` öffnen und mit dem Setup-Token den ersten Administrator anlegen.

## Entwicklung

Voraussetzungen: Go (Version aus `go.mod`, wird automatisch geladen), Node.js 22, `make`.

```bash
make web-deps   # einmalig: npm-Abhängigkeiten der Weboberfläche
make web        # Weboberfläche bauen und in das Go-Binary einbetten
make run        # Server starten: http://localhost:8080
```

Für die Arbeit an der Oberfläche mit Hot-Reload in einem zweiten Terminal `make dev-web` (Vite, leitet `/api` an `localhost:8080` weiter).

| Befehl | Zweck |
|---|---|
| `make test` | Go-Tests (PostgreSQL-Test nur mit `CON10ER_TEST_POSTGRES_DSN`) |
| `make lint` | `go vet`, golangci-lint, Prettier und svelte-check |
| `make generate` | Go-Server-Code und TypeScript-Typen aus `api/openapi.yaml` erzeugen |
| `make build` | `bin/con10er-server` und `bin/con10er-agent` bauen |
| `make docker` | Container-Image bauen |

### Konfiguration (Umgebungsvariablen)

| Variable | Standard | Bedeutung |
|---|---|---|
| `CON10ER_LISTEN` | `:8080` | Adresse des HTTP-Servers |
| `CON10ER_DATA_DIR` | `./data` (Image: `/data`) | Datenverzeichnis |
| `CON10ER_DB_DRIVER` | `sqlite` | `sqlite` oder `postgres` |
| `CON10ER_DB_DSN` | `<DATA_DIR>/con10er.db` | Verbindung; bei PostgreSQL Pflicht, z. B. `postgres://user:pass@host/db` |
| `CON10ER_LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error` |
| `CON10ER_LOG_FORMAT` | `json` | `json` oder `text` |
| `CON10ER_LOCAL_DOCKER` | `true` | Lokalen Docker-Host als Umgebung „local“ einbinden |
| `CON10ER_DOCKER_HOST` | `unix:///var/run/docker.sock` | Adresse des lokalen Docker-Daemons |
| `CON10ER_COOKIE_SECURE` | `auto` | `auto` (Secure-Flag bei HTTPS), `true` oder `false` |
| `CON10ER_TRUSTED_PROXIES` | – | Kommagetrennte IPs/CIDRs von Reverse-Proxys, deren `X-Forwarded-For`/`-Proto` gelten |
| `CON10ER_SESSION_IDLE` | `12h` | Sitzung endet nach dieser Zeit ohne Aktivität |
| `CON10ER_SESSION_MAX_AGE` | `168h` | Sitzung endet spätestens nach dieser Zeit |

### Endpunkte

- `GET /healthz`: Prozess lebt
- `GET /readyz`: Datenbank erreichbar
- `/api/v1/...`: Anmeldung, Benutzer, Umgebungen, Container, Audit-Log – vollständig beschrieben in [`api/openapi.yaml`](api/openapi.yaml)
- `GET /api/v1/environments/{envId}/containers/{containerId}/logs/stream`: Live-Logs per WebSocket
