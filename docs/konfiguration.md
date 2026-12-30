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
| `CON10ER_LISTEN` | `:8080` | Adresse des HTTP-Servers. Er läuft immer (Healthcheck, Agenten, Reverse-Proxy); TLS übernimmt ein Reverse-Proxy (siehe [Reverse-Proxy](reverse-proxy.md)) oder CON10ER selbst (siehe [HTTPS im Server](#https-im-server)). |
| `CON10ER_DATA_DIR` | `./data` (Image: `/data`) | Datenverzeichnis: SQLite-Datenbank, `secret.key`, interne CA (`pki/`), Terminal-Aufzeichnungen (`recordings/`), Arbeits- und Upload-Verzeichnisse. |
| `CON10ER_DB_DRIVER` | `sqlite` | `sqlite` oder `postgres`. |
| `CON10ER_DB_DSN` | `<DATA_DIR>/con10er.db` | Verbindung zur Datenbank. Bei SQLite ein Dateipfad (oder `file:…?…`), bei PostgreSQL Pflicht, z. B. `postgres://con10er:geheim@db:5432/con10er?sslmode=verify-full`. Der DSN wird nie geloggt. |
| `CON10ER_LOG_LEVEL` | `info` | `debug`, `info`, `warn` oder `error`. |
| `CON10ER_LOG_FORMAT` | `json` | `json` oder `text`. |
| `CON10ER_SECRET_KEY` | – | Hauptschlüssel (Base64, 32 Byte) für alle verschlüsselt gespeicherten Geheimnisse (Stack-Secrets, TOTP, Git-, Backup-, Benachrichtigungs- und IdP-Zugangsdaten). Ohne Angabe wird `<DATA_DIR>/secret.key` beim ersten Start erzeugt. **Ohne diesen Schlüssel sind gesicherte Daten unbrauchbar** – siehe [Datensicherung](datensicherung.md). Erzeugen: `openssl rand -base64 32`. |

### Netz, Sitzungen und Cookies

| Variable | Standard | Bedeutung |
|---|---|---|
| `CON10ER_PUBLIC_URL` | – | Adresse, unter der Browser und Agenten den Server erreichen, z. B. `https://con10er.example.com` (muss mit `http://` oder `https://` beginnen). Bestimmt Registrierungsbefehle der Agenten, Webhook-URLs, OIDC-Redirect-URL sowie Relying-Party-ID und Origin für WebAuthn. Ohne Angabe aus der Anfrage abgeleitet. **In Produktion setzen.** Ist sie gesetzt, zeigt CON10ER Edge die Oberfläche nur unter diesem Namen, den Namen des Server-Zertifikats, den weiteren Adressen (**Domains → Eingang**) sowie IP-Adressen und Heimnetz-Namen; andere Namen ohne Route bekommen eine neutrale Seite. |
| `CON10ER_TRUSTED_PROXIES` | – | IPs oder CIDRs von Reverse-Proxys, deren `X-Forwarded-For` und `X-Forwarded-Proto` ausgewertet werden (z. B. `172.18.0.0/16`). Von anderen Absendern werden diese Header ignoriert. |
| `CON10ER_COOKIE_SECURE` | `auto` | `auto`: Secure-Flag der Cookies, wenn die Anfrage über HTTPS kam (direkt oder laut vertrauenswürdigem Proxy); `true`: immer; `false`: nie. Hinter einem TLS-Proxy `true` setzen. |
| `CON10ER_SESSION_IDLE` | `12h` | Sitzung endet nach dieser Zeit ohne Aktivität. |
| `CON10ER_SESSION_MAX_AGE` | `168h` | Sitzung endet spätestens nach dieser Zeit. |

### HTTPS im Server

Ohne diese Variablen ist HTTPS aus und wird in der Oberfläche unter **Einstellungen → Server & TLS** eingerichtet (in der
Datenbank gespeichert, Recht `settings:manage`). Ist `CON10ER_TLS_MODE` gesetzt, gelten nur die Variablen; die
Oberfläche zeigt sie dann schreibgeschützt an.

| Variable | Standard | Bedeutung |
|---|---|---|
| `CON10ER_TLS_MODE` | – | `off`, `custom` (eigenes Zertifikat aus Dateien) oder `acme` (Let’s Encrypt oder eine andere ACME-CA, HTTP-01). |
| `CON10ER_TLS_PORT` | `8443` | HTTPS-Port. Die Adresse (Host) kommt aus `CON10ER_LISTEN`. Ohne `CON10ER_TLS_MODE` ist er (wie `CON10ER_TLS_HTTP_PORT`) nur die Vorbelegung unter **Einstellungen → Server & TLS**, z. B. `443` mit `install.sh --edge`. |
| `CON10ER_TLS_HTTP_PORT` | `80` | Port für die Weiterleitung auf HTTPS und die ACME-Challenge (`0` = keiner). Ist er gleich dem Port von `CON10ER_LISTEN`, übernimmt dieser Listener beides. HTTP-01 prüft die CA immer auf Port 80 von außen; ein anderer Port braucht eine Port-Weiterleitung 80 → Port. |
| `CON10ER_TLS_REDIRECT` | `true` | Klartext-Anfragen mit `308` auf HTTPS umleiten. Ausgenommen: `/healthz`, `/readyz`, `/agent/*` (Agenten-Tunnel), `/.well-known/acme-challenge/*` und Anfragen, die ein Proxy schon mit `X-Forwarded-Proto: https` weiterreicht. |
| `CON10ER_TLS_HSTS` | `false` | `Strict-Transport-Security: max-age=31536000` senden. Erst einschalten, wenn HTTPS dauerhaft funktioniert. |
| `CON10ER_TLS_CERT_FILE` | – | Modus `custom`: Zertifikatskette (PEM, Server-Zertifikat zuerst). Änderungen an den Dateien werden ohne Neustart übernommen (Prüfung alle 10 s). |
| `CON10ER_TLS_KEY_FILE` | – | Modus `custom`: privater Schlüssel (PEM). |
| `CON10ER_TLS_ACME_DOMAINS` | – | Modus `acme`: Domains (Liste), müssen per DNS auf den Server zeigen. Keine Wildcards (HTTP-01). |
| `CON10ER_TLS_ACME_EMAIL` | – | Kontakt für das ACME-Konto (Ablaufhinweise der CA). |
| `CON10ER_TLS_ACME_DIRECTORY` | `production` | `production` (Let’s Encrypt), `staging` (Let’s Encrypt Staging) oder die `https://`-URL eines anderen ACME-Verzeichnisses. |
| `CON10ER_TLS_ACME_CA_FILE` | – | Zusätzliche Wurzelzertifikate (PEM) für die Verbindung zum ACME-Server, z. B. eine eigene CA (step-ca) oder Pebble beim Testen. Gilt auch für Einstellungen aus der Oberfläche. |

Verhalten:

- TLS 1.2 oder neuer, für TLS 1.2 nur ECDHE mit AES-GCM oder ChaCha20-Poly1305; HTTP/2 wird angeboten.
- ACME: Konto-Schlüssel und Zertifikat liegen verschlüsselt (mit `CON10ER_SECRET_KEY`) in der Datenbank. Das Zertifikat
  (ECDSA P-256) wird 30 Tage vor Ablauf erneuert, die Prüfung läuft alle 12 Stunden; „Jetzt erneuern“ holt sofort ein
  neues. Fehlschläge erscheinen im Verlauf der Seite.
- Ein hochgeladenes Zertifikat (Oberfläche) wird mit dem Schlüssel verschlüsselt gespeichert.
- Änderungen in der Oberfläche starten nur den HTTPS- und den Weiterleitungs-Listener neu, im laufenden Prozess. Der
  Listener von `CON10ER_LISTEN` bleibt, offene Sitzungen bleiben gültig. Lässt sich ein Port nicht öffnen, bleiben die
  bisherigen Listener aktiv und die Änderung wird abgelehnt.
- Der Agenten-Tunnel ist davon unabhängig: Agenten sprechen immer gegenseitig geprüftes TLS mit der internen CA und
  funktionieren über `http://`- wie über `https://`-Adressen. Ein vorhandener Reverse-Proxy auf `CON10ER_LISTEN`
  funktioniert weiter (Modus `off` ist der Standard).
- Im Container darf der Server als Nicht-root Ports unter 1024 öffnen (Docker erlaubt das seit 20.10); die Ports im
  Compose-File veröffentlichen, z. B. `"80:80"` und `"443:8443"`.

### Selbst-Update

Die Update-Prüfung liest die Releases von `CallMeTechie/CON10ER` auf GitHub (Kanal, Zeitpunkt und Benachrichtigung unter
**Einstellungen → Updates**, Recht `system:update`). Vor jeder Installation wird die keylose cosign-Signatur des
Release-Workflows geprüft (Identität `https://github.com/CallMeTechie/CON10ER/.github/workflows/release.yml@refs/tags/v<Version>`,
Aussteller `https://token.actions.githubusercontent.com`, Vertrauensanker der öffentlichen Sigstore-Instanz per TUF, im
Cache `<DATA_DIR>/sigstore`); ohne gültige Signatur wird nichts installiert. Container-Installationen prüfen die
Signatur des Images (Sigstore-Bundle als OCI-Referrer), Binary-Installationen `SHA256SUMS` und das Binary. Ablauf und Grenzen: [Selbst-Update](selbst-update.md).

| Variable | Standard | Bedeutung |
|---|---|---|
| `CON10ER_UPDATE_CHECK` | `true` | Update-Prüfung bei GitHub erlauben. `false`: keine Verbindung zu GitHub, keine Updates aus der Oberfläche. |

Erreichbar sein müssen dafür `api.github.com`, `raw.githubusercontent.com`, `github.com` (Binaries), `ghcr.io`
(Images) und `tuf-repo-cdn.sigstore.dev` (Sigstore-Vertrauensanker).

### Lizenz und Shop

Die Lizenz prüft CON10ER bei ACTIV.8 (Schlüssel, signiertes Token, öffentliche Schlüssel als JWKS, EOL-Datei). Kaufen,
Wechseln und Kündigen laufen im Shop; die Lizenzseite verlinkt nur dorthin. CON10ER kennt weder Zahlungs- noch
Shop-Schlüssel und ruft nie die Admin-API von ACTIV.8 auf. Ablauf: Handbuch, Kapitel „Lizenz und Editionen“.

| Variable | Standard | Bedeutung |
|---|---|---|
| `CON10ER_LICENSE_URL` | `https://activ8.dev` | Basisadresse von ACTIV.8 für Prüfung, öffentliche Schlüssel und EOL-Datei. |
| `CON10ER_SHOP_URL` | `https://con10er.com` | Basisadresse des Shops. „Upgrade“ öffnet `<Shop>/kaufen?plan=<Plan>&interval=<month\|year\|lifetime>&return=<Lizenzseite>`, „Abo verwalten“ `<Shop>/konto?return=<Lizenzseite>`. Der Rücksprung (`CON10ER_PUBLIC_URL` + `/settings?tab=license&license=return`) löst sofort eine Online-Prüfung aus. CON10ER Cloud (0.11.0) verlinkt „Im Shop upgraden“ auf `<Shop>/de/konto/cloud` und „Im Shop-Admin“ auf `<Shop>/de/admin/kunden`. |
| `CON10ER_VENDOR_SUPPORT_URL` | `https://con10er.com` | Support-API des Herstellers: Dorthin gibt der Betreiber Support-Anfragen weiter (Lizenzschlüssel als Bearer-Token, Installations-ID im Kopf `X-CON10ER-Installation`); Antworten holt der Server jede Minute ab. Nur mit Pro-, Provider- oder Betreiber-Lizenz und nicht offline. Im Fernsupport schickt der Server auch die Modellrunden des Hersteller-Assistenten dorthin (0.8.0, `/api/remote-assist/v1/…`, siehe [Fernsupport](fernsupport.md)). |
| `CON10ER_EXTERNAL_SCAN_URL` | `https://con10er.com/api/scan/external/v1` | Prüfdienst des Externen Scans (Scanner-Modul „Externer Scan“): CON10ER schickt `POST <URL>/scans` mit den zu prüfenden Domains, Lizenzschlüssel als Bearer-Token und Installations-ID im Kopf `X-CON10ER-Installation`. Vertrag in [Externer Scan – API des Prüfdienstes](externer-scan-api.md). Mit „von diesem Server aus“ (Einstellungen › Server › Scanner-Module) prüft der Server selbst und braucht den Dienst nicht. |

Erreichbar sein muss `activ8.dev` (für Weitergaben an den Hersteller auch `con10er.com`). Server ohne Internet spielen Lizenzdatei, öffentliche Schlüssel und EOL-Datei unter
**Einstellungen → Lizenz → Server ohne Internet** ein.

### Docker, Agenten und Stacks

| Variable | Standard | Bedeutung |
|---|---|---|
| `CON10ER_LOCAL_DOCKER` | `true` | Den Docker-Host des Servers als Umgebung „local“ einbinden. |
| `CON10ER_DOCKER_HOST` | `unix:///var/run/docker.sock` | Adresse des lokalen Docker-Daemons (auch `tcp://…`). |
| `CON10ER_AGENTS` | `true` | Entfernte Hosts über `con10er-agent` zulassen (Endpunkte `/agent/v1/*`, interne CA). |
| `CON10ER_AGENT_IMAGE` | `ghcr.io/callmetechie/con10er-agent:<Serverversion>` | Image im angezeigten Registrierungsbefehl. Standard ist das Agent-Image derselben Version wie der Server, z. B. `ghcr.io/callmetechie/con10er-agent:0.15.0`. |
| `CON10ER_COMPOSE_BINARY` | Suche in üblichen Pfaden | Pfad zu `docker-compose` (im Server-Image enthalten). Ohne Fund sind Stacks abgeschaltet. |
| `CON10ER_STACKS_HOST_DIR` | `/opt/con10er/stacks` | Relative Pfade in Compose-Dateien zeigen auf dem Ziel-Host auf `<dir>/<stack>`. |
| `CON10ER_TERMINAL_RECORDING` | `true` | Container-Terminals als asciicast unter `<DATA_DIR>/recordings` aufzeichnen. Host-Terminals werden immer aufgezeichnet. |
| `CON10ER_HOST_SHELL_MAX_SESSIONS` | `2` | Gleichzeitige Host-Terminals pro Host (≥ 1). |
| `CON10ER_HOST_SHELL_MAX_DURATION` | `60m` | Maximale Dauer einer Host-Terminal-Sitzung. |
| `CON10ER_HOST_SHELL_IDLE_TIMEOUT` | `15m` | Host-Terminal endet nach dieser Zeit ohne Eingabe. |

### Git

| Variable | Standard | Bedeutung |
|---|---|---|
| `CON10ER_GIT_ALLOW_PRIVATE` | `false` | Git-Repositories und Git-Anbieter auf Hosts in privaten, Loopback- oder Link-Local-Netzen erlauben (z. B. Gitea im LAN). Metadaten-Adressen bleiben gesperrt. |
| `CON10ER_GIT_POLLING` | `true` | Git-Polling für Stacks mit `pollIntervalSeconds` > 0 ausführen. |

### CON10ER Cloud

Nur für Betreiber, deren Shop Arbeitsbereiche auf diesem Server verkauft (0.11.0). Ablauf: Handbuch, „Cloud-Kunden und
Shop-Anbindung“.

| Variable | Standard | Bedeutung |
|---|---|---|
| `CON10ER_CLOUD` | `off` | `on` schaltet die Cloud-Schnittstelle (`/api/v1/cloud/…`), die Seite Einstellungen › Server › Cloud-Kunden und den stündlichen Lebenszyklus ein (Erinnerungen 7 Tage und 1 Tag vor der Löschung, Löschung gekündigter Mandanten, Hinweis auf überfällige Testphasen). `off`: Die Endpunkte antworten 404 `cloud_disabled`; Limits, „nur lesen“ und Sperren bestehender Cloud-Mandanten gelten weiter. Andere Werte als `on`/`off` verhindern den Start. Einladungen und die Löschung gekündigter Mandanten brauchen den E-Mail-Versand: Ohne zugestellte Ankündigung löscht CON10ER nicht. |

Der Shop meldet sich mit einem Token der Berechtigung `cloud:manage` an. Es entsteht über „Shop verbinden“ und liegt als
Secret `CON10ER_CLOUD_TOKEN` im Stack des **Shops**; der CON10ER-Server selbst liest diese Variable nicht.

Alles Weitere stellt ein Plattform-Administrator in CON10ER ein, ohne Variablen: die Hosts, auf denen die Stacks der Kunden
laufen, Obergrenzen je Stack, App-Domain und Backup-Ziel. Wie du einen Host dafür vorbereitest, steht in
[Hosts für CON10ER Cloud vorbereiten](cloud-hosts.md).

| Einstellung | Standard | Bedeutung |
|---|---|---|
| Arbeitsspeicher je Container | 3072 MB | harte Grenze, 0 = keine |
| CPU-Kerne je Container | 2 | harte Grenze, 0 = keine |
| Prozesse je Container | 512 | harte Grenze, 0 = keine |
| Container je Stack | 10 | harte Grenze, 0 = keine |
| Speicherplatz je Stack | 20 GB | wird stündlich gemessen, nur Hinweis |
| Speicherplatz je Kunde | 50 GB | Volumes, Container und Images zusammen; darüber keine neuen Images, Deploys und Stacks |
| Freigegebene Domains | leer | Domains, die ein Kunde benutzen darf, obwohl jemand anderes eine darüber oder darunter hat |
| App-Domain | leer | automatische Adressen `<stack>-<kurzname>.<App-Domain>`; leer = keine |
| Backup-Ziel | leer | S3, SFTP oder REST; leer = keine Sicherung |
| Uhrzeit, Aufbewahrung | 03:10, 7 Tage | tägliche Sicherung (Zeitzone Europe/Berlin) |

### Dateien

| Variable | Standard | Bedeutung |
|---|---|---|
| `CON10ER_FILES_READ_ONLY` | `false` | Datei-Browser serverweit nur lesend. |
| `CON10ER_FILES_MAX_UPLOAD` | `512MiB` | Größte Upload-Anfrage des Datei-Browsers (> 0). |
| `CON10ER_FILES_HELPER_IMAGE` | `busybox:1.37` | Image der kurzlebigen Hilfscontainer für Volumes (braucht `rm` und `mv`). |
| `CON10ER_PORT_PROBE` | `on` | Portprüfung vor Installation und Deploy: `on` startet für Ports, die kein Container belegt, kurz einen Prüf-Container aus dem Image von `CON10ER_FILES_HELPER_IMAGE` (braucht `true`), der genau diese Ports veröffentlicht – so findet CON10ER auch Programme außerhalb von Docker. `off`: solche Ports gelten als „unbekannt“. |

### Jobs, Scans und Updates

| Variable | Standard | Bedeutung |
|---|---|---|
| `CON10ER_JOBS` | `true` | Job-Runner, Zeitpläne und Aufräumen ausführen. `false`: Jobs lassen sich ansehen, aber nicht starten. |
| `CON10ER_JOB_WORKERS` | `4` | Gleichzeitig laufende Jobs (1–64). |
| `CON10ER_JOB_RETENTION_DAYS` | `30` | Fertige Jobs nach so vielen Tagen löschen (`0` = behalten). |
| `CON10ER_SCANNER` | `grype` | Standard-Scanner: `grype` oder `trivy`; gilt, solange unter Einstellungen › Server › Schwachstellen-Scans nichts gewählt ist. |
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
| `CON10ER_IDP_ALLOW_PRIVATE` | `false` | OIDC-Anbieter und LDAP-Server in privaten Netzen erlauben (z. B. Keycloak oder AD im LAN). Gilt nur für serverweite Anbieter: Anbieter, die Cloud-Mandanten selbst einrichten, müssen immer über `https` an einer öffentlichen Adresse erreichbar sein. |
| `CON10ER_IDP_ALLOW_HOSTS` | – | Immer erlaubte Identitätsanbieter (Liste). Gilt nur für serverweite Anbieter. |
| `CON10ER_RESTIC_IMAGE` | `restic/restic:0.18.1` | restic-Image, mit dem Backups auf den Hosts laufen. |
| `CON10ER_PG_DUMP_IMAGE` | `postgres:<Hauptversion>-alpine` | Image mit `pg_dump` für die Sicherung einer PostgreSQL-Datenbank von CON10ER (Standard: passend zur Hauptversion des Servers). |
| `CON10ER_BACKUP_ALLOW_PRIVATE` | `false` | S3- und REST-Backup-Ziele in privaten Netzen erlauben (z. B. MinIO im LAN). |
| `CON10ER_BACKUP_ALLOW_HOSTS` | – | Immer erlaubte Backup-Ziele (Liste). |

### KI-Assistent

| Variable | Standard | Bedeutung |
|---|---|---|
| `CON10ER_ASSISTANT_ALLOW_PRIVATE` | `false` | Modellanbieter in privaten Netzen erlauben (z. B. ein lokales Gateway). |
| `CON10ER_ASSISTANT_ALLOW_HOSTS` | – | Immer erlaubte Modellanbieter (Liste). |
| `CON10ER_MCP_RATE_LIMIT` | `120` | MCP-Anfragen pro Minute und API-Token (mindestens 1; OAuth-Clients zählen über das API-Token ihres Dienstkontos). |
| `CON10ER_OAUTH_ALLOW_HOSTS` | – | Hosts, deren Client ID Metadata Documents (OAuth-Clients des MCP-Servers) auch an internen Adressen abgerufen werden dürfen (Liste). Ohne Eintrag nur öffentliche Adressen. |
| `CON10ER_ASSISTANT_RETENTION_DAYS` | `90` | Chat-Unterhaltungen werden nach so vielen Tagen ohne Änderung gelöscht (`0` behält sie). |

Anbieter-URL, Modell und API-Schlüssel werden in der Oberfläche unter Einstellungen → KI-Assistent eingetragen, nicht
über Umgebungsvariablen.

**OAuth für MCP-Clients (0.4.1).** Der MCP-Server `/mcp` ist zugleich ein OAuth-2.1-Autorisierungsserver nach der
MCP-Spezifikation (Revision 2026-07-28): Protected Resource Metadata unter
`/.well-known/oauth-protected-resource/mcp` (und `/.well-known/oauth-protected-resource`), Server-Metadaten unter
`/.well-known/oauth-authorization-server`, Endpunkte `/oauth/authorize`, `/oauth/token` und `/oauth/revoke`. Issuer
ist `CON10ER_PUBLIC_URL`, die Ressource `<CON10ER_PUBLIC_URL>/mcp`; ohne `CON10ER_PUBLIC_URL` gilt die Adresse der
Anfrage, für Claude & Co. muss es aber die öffentliche HTTPS-Adresse sein. Clients melden sich mit einem Client ID
Metadata Document an (Client-ID = HTTPS-URL; nur öffentliche Clients, PKCE mit S256 ist Pflicht, keine dynamische
Registrierung). Zugriffstokens gelten 1 Stunde und nur für `/mcp`, Refresh-Tokens rotieren bei jeder Nutzung und
gelten 30 Tage gleitend; ein zweites Mal vorgelegtes Refresh-Token widerruft den ganzen Zugriff. Jede Zustimmung
arbeitet über ein API-Token des gewählten Dienstkontos (Rolle Assistent). Der Server ruft die Dokumente der Clients
ausgehend per HTTPS ab, ohne Proxy, nie an internen Adressen (außer `CON10ER_OAUTH_ALLOW_HOSTS`), höchstens 16 KiB, ohne
Weiterleitungen, und speichert sie zwischen (Cache-Control, 1 Minute bis 24 Stunden).

### Kommandozeile

| Aufruf | Wirkung |
|---|---|
| `con10er-server -version` | Version, Commit, Build-Datum und Go-Version ausgeben. |
| `con10er-server -healthcheck` | `/healthz` des laufenden Servers (Adresse aus `CON10ER_LISTEN`, Wildcard-Adressen über Loopback) prüfen; Exit-Code 0 = gesund. Wird vom `HEALTHCHECK` des Images genutzt. |
| `con10er-server update-helper …` | Intern: läuft im kurzlebigen Hilfscontainer eines Selbst-Updates und ersetzt den Container (siehe [Selbst-Update](selbst-update.md)). Gibt es ebenso beim Agenten. |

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

## Compose-Datei und Installationsskript (`.env`)

Diese Variablen liest nicht der Server, sondern `docker compose` aus der `.env` neben `compose.yaml`
(`deploy/docker-compose.yml`); `scripts/install.sh` legt sie an (siehe [Installation](installation.md#installationsskript)).

| Variable | Standard | Bedeutung |
|---|---|---|
| `CON10ER_VERSION` | Version des Releases | Image-Tag, z. B. `0.4.1`. |
| `CON10ER_BIND` | leer (alle Adressen) | Host-Adresse, auf der Docker den Port der Weboberfläche veröffentlicht: leer = alle Adressen (IPv4 und IPv6), `127.0.0.1` = nur der Server selbst (Zugriff per SSH-Tunnel oder über einen Reverse-Proxy auf demselben Host), sonst eine Adresse des Hosts, IPv6 in eckigen Klammern (`[::1]`). `install.sh` setzt mit `--domain` oder `--edge` `127.0.0.1`, sonst leer; `--bind`/`--local` überschreiben das. `0.0.0.0` veröffentlicht nur auf IPv4. Docker veröffentlicht Ports an der Firewall des Hosts vorbei; bis HTTPS läuft, spricht der Port unverschlüsselt HTTP. |
| `CON10ER_PORT` | `8080` | Host-Port der Weboberfläche (nur die Zahl; eine Adresse gehört in `CON10ER_BIND`). Ältere `.env` mit `CON10ER_PORT=127.0.0.1:8080` teilt `install.sh` beim nächsten Lauf auf. |
| `CON10ER_DATA` | `con10er_data` | Docker-Volume oder Host-Verzeichnis (Eigentümer `65532`) für `/data`. |
| `CON10ER_CONTAINER_NAME` | `con10er` | Name des Containers. |
| `DOCKER_GID` | `999` | Gruppen-ID des Docker-Sockets (`stat -c %g /var/run/docker.sock`). |
| `CON10ER_EDGE_HTTP_PORT`, `CON10ER_EDGE_HTTPS_PORT` | `80`, `443` | Nur mit `compose.edge.yaml` (`install.sh --edge`): Host-Ports für CON10ER Edge und das HTTPS des Servers. |
| `CON10ER_IPV6` | – | `off` nach `install.sh --no-ipv6`: Das Skript schlägt das Netz mit IPv6 (`compose.ipv6.yaml`) nicht mehr vor, siehe [IPv6](installation.md#ipv6). |
| `CON10ER_COMPOSE_SHA256` | – | Prüfsumme der von `install.sh` geschriebenen `compose.yaml`; weicht die Datei ab, ersetzt das Skript sie beim Update nicht. |

### Weitere Variablen an den Server geben

Aus der `.env` gibt die mitgelieferte `compose.yaml` nur `CON10ER_PUBLIC_URL`, `CON10ER_SECRET_KEY` und `CON10ER_CLOUD`
(ab 0.15.1) an den Server weiter. Alle anderen Variablen des Servers wirken in der `.env` allein nicht. Lege für sie neben
`compose.yaml` eine Zusatzdatei an, zum Beispiel `compose.local.yaml`:

```yaml
services:
  con10er:
    environment:
      CON10ER_LOG_LEVEL: debug
```

Nimm sie in der `.env` in `COMPOSE_FILE` auf und starte CON10ER mit `docker compose up -d` neu. Steht dort schon etwas, hänge
die Datei hinten an, sonst schreibe:

```bash
COMPOSE_FILE=compose.yaml:compose.local.yaml
```

`install.sh` lässt die Zusatzdatei und den Eintrag bei Updates stehen. Ändere `compose.yaml` nicht selbst: Das Skript ersetzt
eine geänderte Datei nicht mehr, und Verbesserungen neuer Versionen kämen dann nicht an.

## Nur für Tests

Diese Variablen wertet nur die Testsuite aus (`go test`), nie der Server oder Agent:
`CON10ER_TEST_POSTGRES_DSN` (PostgreSQL-Tests; mit `CON10ER_TEST_DRIVER=postgres` laufen auch die Servertests
dort, jeder in einer eigenen Datenbank, der Benutzer muss Datenbanken anlegen dürfen), `CON10ER_TEST_DOCKER`, `CON10ER_TEST_DOCKER_IMAGE`,
`CON10ER_TEST_RESTIC_IMAGE`, `CON10ER_TEST_SCAN`, `CON10ER_TEST_SCAN_IMAGE`, `CON10ER_TEST_PEBBLE_*`
(ACME gegen Pebble, gesetzt von `scripts/test-acme-pebble.sh`), `CON10ER_TEST_REAL_SIGSTORE` (Prüfung eines echten
Sigstore-Bundles von ghcr.io).

`CON10ER_UPDATE_INSECURE_SKIP_VERIFY` und `CON10ER_UPDATE_API_URL` wirken nur in Test-Builds mit dem Build-Tag
`con10er_insecure_update` (Ende-zu-Ende-Test `scripts/e2e-selfupdate.sh` mit lokal gebauten, unsignierten Images). In
regulären Builds bricht der Server mit diesen Variablen den Start ab; die Signaturprüfung lässt sich dort nicht
abschalten.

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

## DNS (M28)

Der eingebaute DNS-Server lauscht nur, solange eine Zone mit „CON10ER als DNS-Server“ existiert. Im Container
Port 53 für UDP und TCP veröffentlichen (`"53:53/udp"`, `"53:53/tcp"`) und `cap_add: [NET_BIND_SERVICE]` setzen,
oder auf einem hohen Port lauschen und diesen auf 53 abbilden.

| Variable | Standard | Bedeutung |
|---|---|---|
| `CON10ER_DNS` | `auto` | `off` schaltet den DNS-Server ab (Zonen beim Anbieter funktionieren weiter). |
| `CON10ER_DNS_LISTEN` | `:53` | Adresse des DNS-Servers (UDP und TCP), z. B. `:5353` hinter einer Portabbildung. |

## GateControl (M25, M29)

Die Verbindung zu GateControl (URL, Integrations-Token) stellst du in der Oberfläche unter Domains › GateControl ein;
das Token wird verschlüsselt in der Datenbank gespeichert.

| Variable | Standard | Bedeutung |
|---|---|---|
| `CON10ER_GATEWAY_IMAGE` | gepinnt | Image des Gateways `con10er-gateway` auf den Hosts (Standard: die von CON10ER festgelegte Version von `ghcr.io/callmetechie/gatecontrol-gateway-container`). |
| `CON10ER_PROXY_UI_UPSTREAM` | – | `host:port`, unter dem das Gateway die Oberfläche von CON10ER erreicht (Route auf die CON10ER-Oberfläche). Standard: selbst ermittelt (eigener Container im gemeinsamen Netzwerk oder `host.docker.internal`). |

Ausgehend spricht CON10ER HTTPS mit dem GateControl-Server. Die Gateways sprechen HTTPS mit GateControl; im Modus
Direkt veröffentlichen sie einen mTLS-Port (Standard 8443) auf dem Host.

Erreicht das Gateway die Oberfläche von CON10ER nicht über ein gemeinsames Docker-Netz (etwa über
`host.docker.internal`), trägt CON10ER die Adresse als `GC_ALLOW_TARGETS` in die `gateway.env` ein, damit der
Host-Guard des Gateways sie zulässt. Routen-Standards (HTTPS-Umleitung, HSTS, Upload-Grenze, WAF) stellst du unter
Domains › GateControl ein; die WAF braucht in GateControl den Lizenzwert `waf` und GateControl mit `con10er-v0.2`.

Ausgehend nutzt CON10ER DNS (UDP/TCP 53) zu `1.1.1.1`, `8.8.8.8`, `9.9.9.9`, `208.67.222.222`, `216.239.32.10` und den
Nameservern der übergeordneten Zonen sowie HTTPS zu `api.cloudflare.com`, `api.hetzner.cloud`, `api.domrobot.com`,
`api.hosting.ionos.com`, `api.eu.ovhcloud.com`, `api.ca.ovhcloud.com`, `api.us.ovhcloud.com` und `desec.io`, wenn eine Zone den jeweiligen Anbieter nutzt.
Mit einem OVH-Dienstkonto kommt die Anmeldung der Region dazu: `www.ovh.com`, `ca.ovh.com` oder `us.ovhcloud.com`.

