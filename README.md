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

Meilenstein **M3 (Stacks)**: Compose-Stacks mit Entwurf, Prüfung, Deploy-Vorschau, Revisionen, Rollback und
verschlüsselten Secrets; Listen für Images, Netzwerke und Volumes. Davor **M2 (Mehrere Hosts)**: zusätzlich zu M1 (Benutzer, Rollen, Audit-Log mit Hash-Kette, lokaler Docker-Host,
Container-Aktionen, Live-Logs) lassen sich entfernte Docker-Hosts über `con10er-agent` anbinden. Dazu kommen Host- und
Container-Statistiken sowie ein Web-Terminal in Containern mit Aufzeichnung. Weitere Meilensteine siehe [Roadmap](docs/konzept.md#12-roadmap-meilensteine).

### Schnellstart

```bash
DOCKER_GID=$(stat -c %g /var/run/docker.sock) docker compose -f deploy/docker-compose.yml up -d
docker logs con10er 2>&1 | grep setup_token
```

Danach `http://localhost:8080` öffnen und mit dem Setup-Token den ersten Administrator anlegen.

### Weiteren Host anbinden

Unter **Hosts → Host hinzufügen** einen Namen vergeben. CON10ER zeigt dann einen `docker run`-Befehl mit einem
Einmal-Token (15 Minuten gültig) und dem Fingerabdruck der internen CA. Diesen Befehl auf dem neuen Host ausführen:
Der Agent baut eine ausgehende Verbindung zum Server auf (WebSocket, darin gegenseitig geprüftes TLS 1.3). Auf dem
Host muss kein Port geöffnet werden. Der Server muss für den Agenten unter `CON10ER_PUBLIC_URL` erreichbar sein.
Der Agent reicht nur freigegebene Teile der Docker-API durch; Swarm, Plugins, Secrets und Configs sind gesperrt.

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
| `CON10ER_AGENTS` | `true` | Entfernte Hosts über `con10er-agent` zulassen |
| `CON10ER_PUBLIC_URL` | – | Adresse, unter der Agenten den Server erreichen (z. B. `https://con10er.example.com`); ohne Angabe aus der Anfrage abgeleitet |
| `CON10ER_AGENT_IMAGE` | `ghcr.io/callmetechie/con10er-agent:latest` | Image im Registrierungsbefehl |
| `CON10ER_SECRET_KEY` | – | Schlüssel (Base64, 32 Byte) für Stack-Secrets; ohne Angabe wird `<DATA_DIR>/secret.key` erzeugt – **mitsichern!** |
| `CON10ER_COMPOSE_BINARY` | Suche | Pfad zu `docker-compose` (im Image enthalten) |
| `CON10ER_STACKS_HOST_DIR` | `/opt/con10er/stacks` | Relative Pfade in Compose-Dateien zeigen auf dem Ziel-Host auf `<dir>/<stack>` |
| `CON10ER_TERMINAL_RECORDING` | `true` | Terminal-Sitzungen als asciicast unter `<DATA_DIR>/recordings` aufzeichnen |

Agent (`con10er-agent`):

| Variable | Standard | Bedeutung |
|---|---|---|
| `CON10ER_SERVER_URL` | – | Adresse des Servers (nach der Registrierung gespeichert) |
| `CON10ER_ENROLL_TOKEN` | – | Einmal-Token, nur für die erste Registrierung |
| `CON10ER_CA_FINGERPRINT` | – | Erwarteter Fingerabdruck der Server-CA (empfohlen) |
| `CON10ER_AGENT_DATA_DIR` | `/var/lib/con10er-agent` | Schlüssel und Zertifikat des Agenten |
| `CON10ER_DOCKER_HOST` | `unix:///var/run/docker.sock` | Lokaler Docker-Daemon |

### Endpunkte

- `GET /healthz`: Prozess lebt
- `GET /readyz`: Datenbank erreichbar
- `/api/v1/...`: Anmeldung, Benutzer, Umgebungen, Container, Audit-Log – vollständig beschrieben in [`api/openapi.yaml`](api/openapi.yaml)
- `GET /api/v1/environments/{envId}/containers/{containerId}/logs/stream`: Live-Logs per WebSocket
- `GET /api/v1/environments/{envId}/containers/{containerId}/stats/stream`: Container-Statistiken per WebSocket (JSON, etwa einmal pro Sekunde)
- `GET /api/v1/environments/{envId}/containers/{containerId}/exec`: Terminal per WebSocket (Ausgabe binär; Eingabe als JSON `{"type":"input","data":…}` bzw. `{"type":"resize","cols":…,"rows":…}`)
- `POST /agent/v1/enroll`, `GET /agent/v1/connect`: Registrierung und Tunnel der Agenten
