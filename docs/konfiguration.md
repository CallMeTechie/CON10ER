# Konfigurationsreferenz

CON10ER wird ausschließlich über Umgebungsvariablen konfiguriert. Alle Variablen beginnen mit `CON10ER_`. Leere Werte
gelten als nicht gesetzt (dann greift der Standard). Ungültige Werte verhindern den Start: Der Server nennt dann alle
fehlerhaften Variablen auf einmal und beendet sich mit Exit-Code 2.

Quellen im Code: `internal/config/config.go` (Server) und `cmd/con10er-agent/main.go` (Agent).

Formate:

- **Bool:** `true`/`false` (auch `1`/`0`, `t`/`f`).
- **Dauer:** Go-Schreibweise, z. B. `90s`, `15m`, `12h`, `168h` (keine Tage).
- **Größe:** Bytes oder mit Einheit `KiB`/`MiB`/`GiB` (auch `k`, `MB`, …; immer binär, 1 KiB = 1024 Byte).
- **Liste:** kommagetrennt; Hosts können Hostnamen, Muster wie `*.lan`, IP-Adressen oder CIDR-Netze sein.

## Server (`con10er-server`)

### Grundlagen und Datenbank

| Variable | Standard | Bedeutung |
|---|---|---|
| `CON10ER_LISTEN` | `:8080` | Adresse des HTTP-Servers. CON10ER spricht selbst nur HTTP; TLS übernimmt ein Reverse-Proxy (siehe [Reverse-Proxy](reverse-proxy.md)). |
| `CON10ER_DATA_DIR` | `./data` (Image: `/data`) | Datenverzeichnis: SQLite-Datenbank, `secret.key`, interne CA (`pki/`), Terminal-Aufzeichnungen (`recordings/`), Arbeits- und Upload-Verzeichnisse. |
| `CON10ER_DB_DRIVER` | `sqlite` | `sqlite` oder `postgres`. |
| `CON10ER_DB_DSN` | `<DATA_DIR>/con10er.db` | Verbindung zur Datenbank. Bei SQLite ein Dateipfad (oder `file:…?…`), bei PostgreSQL Pflicht, z. B. `postgres://con10er:geheim@db:5432/con10er?sslmode=verify-full`. Der DSN wird nie geloggt. |
| `CON10ER_LOG_LEVEL` | `info` | `debug`, `info`, `warn` oder `error`. |
| `CON10ER_LOG_FORMAT` | `json` | `json` oder `text`. |
| `CON10ER_SECRET_KEY` | – | Hauptschlüssel (Base64, 32 Byte) für alle verschlüsselt gespeicherten Geheimnisse (Stack-Secrets, TOTP, Git-, Backup-, Benachrichtigungs- und IdP-Zugangsdaten). Ohne Angabe wird `<DATA_DIR>/secret.key` beim ersten Start erzeugt. **Ohne diesen Schlüssel sind gesicherte Daten unbrauchbar** – siehe [Datensicherung](datensicherung.md). Erzeugen: `openssl rand -base64 32`. |

### Netz, Sitzungen und Cookies

| Variable | Standard | Bedeutung |
|---|---|---|
| `CON10ER_PUBLIC_URL` | – | Adresse, unter der Browser und Agenten den Server erreichen, z. B. `https://con10er.example.com` (muss mit `http://` oder `https://` beginnen). Bestimmt Registrierungsbefehle der Agenten, Webhook-URLs, OIDC-Redirect-URL sowie Relying-Party-ID und Origin für WebAuthn. Ohne Angabe aus der Anfrage abgeleitet. **In Produktion setzen.** |
| `CON10ER_TRUSTED_PROXIES` | – | IPs oder CIDRs von Reverse-Proxys, deren `X-Forwarded-For` und `X-Forwarded-Proto` ausgewertet werden (z. B. `172.18.0.0/16`). Von anderen Absendern werden diese Header ignoriert. |
| `CON10ER_COOKIE_SECURE` | `auto` | `auto`: Secure-Flag der Cookies, wenn die Anfrage über HTTPS kam (direkt oder laut vertrauenswürdigem Proxy); `true`: immer; `false`: nie. Hinter einem TLS-Proxy `true` setzen. |
| `CON10ER_SESSION_IDLE` | `12h` | Sitzung endet nach dieser Zeit ohne Aktivität. |
| `CON10ER_SESSION_MAX_AGE` | `168h` | Sitzung endet spätestens nach dieser Zeit. |

### Docker, Agenten und Stacks

| Variable | Standard | Bedeutung |
|---|---|---|
| `CON10ER_LOCAL_DOCKER` | `true` | Den Docker-Host des Servers als Umgebung „local“ einbinden. |
| `CON10ER_DOCKER_HOST` | `unix:///var/run/docker.sock` | Adresse des lokalen Docker-Daemons (auch `tcp://…`). |
| `CON10ER_AGENTS` | `true` | Entfernte Hosts über `con10er-agent` zulassen (Endpunkte `/agent/v1/*`, interne CA). |
| `CON10ER_AGENT_IMAGE` | `ghcr.io/callmetechie/con10er-agent:<Serverversion>` | Image im angezeigten Registrierungsbefehl. Standard ist das Agent-Image derselben Version wie der Server, z. B. `ghcr.io/callmetechie/con10er-agent:0.1.0`. |
| `CON10ER_COMPOSE_BINARY` | Suche in üblichen Pfaden | Pfad zu `docker-compose` (im Server-Image enthalten). Ohne Fund sind Stacks abgeschaltet. |
| `CON10ER_STACKS_HOST_DIR` | `/opt/con10er/stacks` | Relative Pfade in Compose-Dateien zeigen auf dem Ziel-Host auf `<dir>/<stack>`. |
| `CON10ER_TERMINAL_RECORDING` | `true` | Container-Terminals als asciicast unter `<DATA_DIR>/recordings` aufzeichnen. Host-Terminals werden immer aufgezeichnet. |
| `CON10ER_HOST_SHELL_MAX_SESSIONS` | `2` | Gleichzeitige Host-Terminals pro Host (≥ 1). |
| `CON10ER_HOST_SHELL_MAX_DURATION` | `60m` | Maximale Dauer einer Host-Terminal-Sitzung. |
| `CON10ER_HOST_SHELL_IDLE_TIMEOUT` | `15m` | Host-Terminal endet nach dieser Zeit ohne Eingabe. |

### Git

| Variable | Standard | Bedeutung |
|---|---|---|
| `CON10ER_GIT_ALLOW_PRIVATE` | `false` | Git-Repositories auf Hosts in privaten, Loopback- oder Link-Local-Netzen erlauben (z. B. Gitea im LAN). |
| `CON10ER_GIT_POLLING` | `true` | Git-Polling für Stacks mit `pollIntervalSeconds` > 0 ausführen. |

### Dateien

| Variable | Standard | Bedeutung |
|---|---|---|
| `CON10ER_FILES_READ_ONLY` | `false` | Datei-Browser serverweit nur lesend. |
| `CON10ER_FILES_MAX_UPLOAD` | `512MiB` | Größte Upload-Anfrage des Datei-Browsers (> 0). |
| `CON10ER_FILES_HELPER_IMAGE` | `busybox:1.37` | Image der kurzlebigen Hilfscontainer für Volumes (braucht `rm` und `mv`). |

### Jobs, Scans und Updates

| Variable | Standard | Bedeutung |
|---|---|---|
| `CON10ER_JOBS` | `true` | Job-Runner, Zeitpläne und Aufräumen ausführen. `false`: Jobs lassen sich ansehen, aber nicht starten. |
| `CON10ER_JOB_WORKERS` | `4` | Gleichzeitig laufende Jobs (1–64). |
| `CON10ER_JOB_RETENTION_DAYS` | `30` | Fertige Jobs nach so vielen Tagen löschen (`0` = behalten). |
| `CON10ER_SCANNER` | `grype` | Standard-Scanner: `grype` oder `trivy`. |
| `CON10ER_SCANNER_GRYPE_IMAGE` | `anchore/grype:v0.122.1` | Image des Grype-Scanners (z. B. Spiegel im eigenen Registry). |
| `CON10ER_SCANNER_TRIVY_IMAGE` | `aquasec/trivy:0.77.0` | Image des Trivy-Scanners. |
| `CON10ER_SCAN_RETENTION_DAYS` | `90` | Scan-Ergebnisse nach so vielen Tagen löschen; der neueste je Image bleibt (`0` = behalten). |
| `CON10ER_REGISTRY_ALLOW_PRIVATE` | `false` | Update-Prüfung gegen Registries in privaten Netzen erlauben. |
| `CON10ER_REGISTRY_ALLOW_HOSTS` | – | Immer erlaubte Registries (Liste). |
| `CON10ER_REGISTRY_PLAIN_HTTP` | – | Registries (`host[:port]`), die ohne TLS angesprochen werden (Liste). |

### Benachrichtigungen, Identitätsanbieter, Backups

Alle ausgehenden Verbindungen zu Zielen, die Benutzer eintragen, laufen über eine Netzsperre (`internal/netguard`):
Private, Loopback- und Link-Local-Adressen sind gesperrt, solange sie nicht ausdrücklich freigegeben sind.

| Variable | Standard | Bedeutung |
|---|---|---|
| `CON10ER_NOTIFY_ALLOW_PRIVATE` | `false` | Benachrichtigungsziele in privaten Netzen erlauben. |
| `CON10ER_NOTIFY_ALLOW_HOSTS` | – | Immer erlaubte Benachrichtigungsziele (Liste). |
| `CON10ER_IDP_ALLOW_PRIVATE` | `false` | OIDC-Anbieter und LDAP-Server in privaten Netzen erlauben (z. B. Keycloak oder AD im LAN). |
| `CON10ER_IDP_ALLOW_HOSTS` | – | Immer erlaubte Identitätsanbieter (Liste). |
| `CON10ER_RESTIC_IMAGE` | `restic/restic:0.18.1` | restic-Image, mit dem Backups auf den Hosts laufen. |
| `CON10ER_PG_DUMP_IMAGE` | `postgres:<Hauptversion>-alpine` | Image mit `pg_dump` für die Sicherung einer PostgreSQL-Datenbank von CON10ER (Standard: passend zur Hauptversion des Servers). |
| `CON10ER_BACKUP_ALLOW_PRIVATE` | `false` | S3- und REST-Backup-Ziele in privaten Netzen erlauben (z. B. MinIO im LAN). |
| `CON10ER_BACKUP_ALLOW_HOSTS` | – | Immer erlaubte Backup-Ziele (Liste). |

### KI-Assistent

| Variable | Standard | Bedeutung |
|---|---|---|
| `CON10ER_ASSISTANT_ALLOW_PRIVATE` | `false` | Modellanbieter in privaten Netzen erlauben (z. B. ein lokales Gateway). |
| `CON10ER_ASSISTANT_ALLOW_HOSTS` | – | Immer erlaubte Modellanbieter (Liste). |
| `CON10ER_MCP_RATE_LIMIT` | `120` | MCP-Anfragen pro Minute und API-Token (mindestens 1). |
| `CON10ER_ASSISTANT_RETENTION_DAYS` | `90` | Chat-Unterhaltungen werden nach so vielen Tagen ohne Änderung gelöscht (`0` behält sie). |

Anbieter-URL, Modell und API-Schlüssel werden in der Oberfläche unter Einstellungen → KI-Assistent eingetragen, nicht
über Umgebungsvariablen.

### Kommandozeile

| Aufruf | Wirkung |
|---|---|
| `con10er-server -version` | Version, Commit, Build-Datum und Go-Version ausgeben. |
| `con10er-server -healthcheck` | `/healthz` des laufenden Servers (Adresse aus `CON10ER_LISTEN`, Wildcard-Adressen über Loopback) prüfen; Exit-Code 0 = gesund. Wird vom `HEALTHCHECK` des Images genutzt. |

## Agent (`con10er-agent`)

| Variable | Standard | Bedeutung |
|---|---|---|
| `CON10ER_SERVER_URL` | – (nach der Registrierung gespeichert) | Adresse des Servers, in der Regel `CON10ER_PUBLIC_URL`. |
| `CON10ER_ENROLL_TOKEN` | – | Einmal-Token für die erste Registrierung (15 Minuten gültig). Nach der Registrierung nicht mehr nötig. |
| `CON10ER_CA_FINGERPRINT` | – | Erwarteter SHA-256-Fingerabdruck der Server-CA. Der Registrierungsbefehl der Oberfläche enthält ihn; **nicht weglassen**, sonst vertraut der Agent bei der Registrierung der CA, die der Server liefert. |
| `CON10ER_AGENT_DATA_DIR` | `/var/lib/con10er-agent` | Privater Schlüssel, Zertifikat, CA und Server-Adresse des Agenten. Als Volume behalten. |
| `CON10ER_DOCKER_HOST` | `unix:///var/run/docker.sock` | Lokaler Docker-Daemon. |
| `CON10ER_PROC_DIR` | `/proc` | Quelle der Host-Statistiken (CPU, Speicher). |
| `CON10ER_DISK_PATH` | `/` | Pfad, dessen Dateisystem für die Plattenbelegung gemessen wird. |
| `CON10ER_AGENT_HOSTNAME` | Inhalt von `/etc/hostname` | Angezeigter Hostname. |
| `CON10ER_AGENT_HOST_SHELL` | `false` | Host-Terminal anbieten (zusätzlich im Server je Umgebung freizuschalten). |
| `CON10ER_AGENT_HOST_SHELL_IMAGE` | `alpine:3.22` | Image des Hilfscontainers für das Host-Terminal (braucht `nsenter`). |
| `CON10ER_AGENT_HOST_SHELL_USER` | `root` | Benutzer auf dem Host für das Host-Terminal. Empfehlung: eigener Wartungsbenutzer. |
| `CON10ER_AGENT_DENY_PRIVILEGED` | `false` | Privilegierte und hostnahe Container sowie privilegierte Exec-Sitzungen abweisen (403 mit Begründung). |
| `CON10ER_LOG_LEVEL` | `info` | wie beim Server. |
| `CON10ER_LOG_FORMAT` | `json` | wie beim Server. |

Ungültige Bool-Werte beim Agenten gelten als `false`.

## Nur für Tests

Diese Variablen wertet nur die Testsuite aus (`go test`), nie der Server oder Agent:
`CON10ER_TEST_POSTGRES_DSN` (PostgreSQL-Tests), `CON10ER_TEST_DOCKER`, `CON10ER_TEST_DOCKER_IMAGE`,
`CON10ER_TEST_RESTIC_IMAGE`, `CON10ER_TEST_SCAN`, `CON10ER_TEST_SCAN_IMAGE`.

## Feste Grenzen

Nicht konfigurierbar, aber für den Betrieb relevant:

| Grenze | Wert |
|---|---|
| Größe einer API-Anfrage | 4 MiB (Datei-Schreiben im Editor bis 5 MiB Inhalt, Uploads nach `CON10ER_FILES_MAX_UPLOAD`) |
| Git-Webhook | 1 MiB, pro Stack 10 auf einmal, dann einer alle 2 s |
| Anmeldung, zweiter Faktor, Passkey, LDAP | pro Client-IP 10 auf einmal, dann einer alle 6 s; Kontosperre ab 5 Fehlversuchen (1 Minute, verdoppelt bis 15 Minuten) |
| Step-up-2FA, Passwortänderung, TOTP abschalten | pro Konto 10 auf einmal, dann einer alle 6 s |
| Agent-Registrierung mit ungültigem Token | serverweit 20 auf einmal, dann eine alle 10 s |
| HTTP-Header lesen | 10 s (`ReadHeaderTimeout`), Leerlauf 120 s |
