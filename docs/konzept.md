# CON10ER – Konzept & Architektur

> **CON10ER – Container management, simplified.** Stand: 08.12.2026, Entwurf v0.1.
> Ein selbst gehosteter Dienst zur Verwaltung von Docker-Hosts, Containern und Compose-Stacks.
> Markenauftritt und Designvorgaben: [brand.md](brand.md).

---

## 1. Ziel und Abgrenzung

CON10ER ist eine Weboberfläche plus API, mit der ein Team **mehrere Docker-Hosts** zentral verwaltet:
Container, Compose-Stacks, Git-Deployments, Terminal und Logs, Dateien und Volumes,
Schwachstellen-Scans, Backups, Zeitpläne – abgesichert durch ein **feingranulares RBAC** und ein **lückenloses Audit-Log**.

### Leitprinzipien

1. **Agent statt offenem Docker-Socket.** Entfernte Hosts verbinden sich *ausgehend* per mTLS zum Server.
   Kein Docker-TCP-Port, keine eingehenden Firewall-Regeln auf den Hosts.
2. **API-first.** Alles, was die Oberfläche kann, kann auch die API (OpenAPI 3.0 als Quelle der Wahrheit; 3.1 sobald `oapi-codegen` es vollständig unterstützt).
3. **Sicher ab Werk.** Deny-by-default-RBAC, Secrets verschlüsselt, jede ändernde Aktion im Audit-Log.
4. **Ein Binary pro Rolle.** `con10er-server` (inkl. eingebetteter Oberfläche) und `con10er-agent`. Keine Laufzeit-Abhängigkeiten außer Docker.
5. **Klein starten, sauber erweitern.** Module mit klaren Schnittstellen; jedes Modul einzeln lieferbar.

### Clean-Room-Regel gegenüber Dockhand

Dockhand steht unter der Business Source License 1.1. Funktionen und Ideen sind nicht geschützt,
**Code, Texte, Übersetzungen, UI-Gestaltung, Logos und Namen schon**. Für CON10ER gilt daher:

- Kein Code, keine Strings, keine Übersetzungsdateien, keine Grafiken aus Dockhand übernehmen.
- Implementierung nur auf Basis öffentlicher Spezifikationen (Docker Engine API, Compose Spec, restic-, Grype-/Trivy-Doku, RFCs).
- Eigenes Designsystem nach den CON10ER-Brand-Guidelines ([brand.md](brand.md)) und eigene Begriffe.

---

## 2. Gesamtarchitektur

```mermaid
flowchart LR
    subgraph Browser
        UI[SvelteKit SPA]
    end

    subgraph Server["con10er-server (Go)"]
        API[REST API + WebSocket]
        AUTH[Auth & RBAC]
        JOBS[Scheduler & Job-Runner]
        HUB[Agent-Hub / Tunnel]
        AUD[Audit-Log]
        GIT[Git-Sync & Webhooks]
        DB[(SQLite / PostgreSQL)]
    end

    subgraph HostA["Docker-Host A"]
        AGA[con10er-agent] --> DA[(Docker Engine)]
    end
    subgraph HostB["Docker-Host B"]
        AGB[con10er-agent] --> DB2[(Docker Engine)]
    end

    UI -- HTTPS/WSS --> API
    API --> AUTH --> HUB
    JOBS --> HUB
    GIT --> JOBS
    API --> AUD
    API --> DB
    AGA -- "ausgehend: WSS + mTLS (multiplexed)" --> HUB
    AGB -- "ausgehend: WSS + mTLS (multiplexed)" --> HUB
    IDP[OIDC / LDAP] -.-> AUTH
    WH[GitHub/GitLab/Gitea Webhooks] -.-> GIT
```

### 2.1 Komponenten

| Komponente | Aufgabe |
|---|---|
| **con10er-server** | API, Auth, RBAC, Datenbank, Scheduler, Git-Sync, Webhooks, Audit, Benachrichtigungen. Liefert die Oberfläche als eingebettete statische Dateien aus (`embed.FS`). |
| **con10er-agent** | Läuft auf jedem Docker-Host (als Container mit Socket-Mount oder als systemd-Dienst). Führt Docker-, Compose-, Datei-, Scan- und Backup-Operationen lokal aus. Baut die Verbindung zum Server selbst auf. |
| **Lokaler Modus** | Für Einzel-Installationen enthält der Server einen eingebauten Agenten, der direkt auf `/var/run/docker.sock` geht. Gleicher Code-Pfad wie der Remote-Agent. |
| **Web-UI** | SvelteKit 3 + Svelte 5, `adapter-static` (SPA), Tailwind 4, xterm.js, CodeMirror 6. Typisierter API-Client aus OpenAPI generiert. |

### 2.2 Verbindungsarten zu Hosts

1. **Agent (Standard, empfohlen):** ausgehende WSS-Verbindung, mTLS mit vom Server signiertem Zertifikat, Multiplexing via `yamux`. Funktioniert hinter NAT.
2. **Lokaler Socket:** nur der Host, auf dem der Server läuft.
3. **Direkt Docker-TCP mit TLS (optional, später):** für Bestandsumgebungen; eingeschränkter Funktionsumfang (keine Datei-/Backup-Jobs ohne Hilfscontainer).

---

## 3. Tech-Stack

### Backend (Go ≥ 1.24)

| Bereich | Wahl | Begründung |
|---|---|---|
| HTTP-Router | `go-chi/chi` | Schlank, Standard-`net/http`-kompatibel |
| API-Vertrag | OpenAPI 3.0 + `oapi-codegen` (strict server) | Ein Vertrag für Go-Server und TS-Client |
| WebSocket | `coder/websocket` | Kontext-fähig, sauberes Close-Handling |
| Multiplexing Agent | `hashicorp/yamux` über WSS | Viele parallele Streams (Logs, Exec, Stats) über eine Verbindung |
| Docker | `github.com/docker/docker/client` (Apache-2.0) | Offizielles SDK |
| Compose | `compose-spec/compose-go` zum Parsen/Validieren, Ausführung über `docker compose` CLI auf dem Agenten | Volle Compose-Kompatibilität ohne Nachbau |
| Datenbank | SQLite (`modernc.org/sqlite`, CGO-frei) als Standard, PostgreSQL optional | Einfache Installation, skalierbar wenn nötig |
| DB-Zugriff | `goose`-Migrationen (je Dialekt ein Ordner, seit M0); `sqlc` für typsichere Queries ab M1 | Typsicher, kein ORM-Overhead |
| Scheduler | `robfig/cron/v3` + eigener Job-Runner mit DB-Queue | Persistente Jobs, Retries, Sperren |
| Git | `go-git/go-git` (Fallback: `git` CLI für exotische Auth) | Kein Shell-Out im Normalfall |
| Auth | `go-webauthn/webauthn`, `pquerna/otp`, `coreos/go-oidc` + `x/oauth2`, `go-ldap/ldap/v3`, `x/crypto/argon2` | Etablierte Bibliotheken |
| Krypto Secrets | AES-256-GCM mit Envelope-Verschlüsselung (Master-Key aus Datei/ENV, später KMS) | Secrets nie im Klartext in der DB |
| Logging/Metriken | `log/slog` (JSON), Prometheus-Endpoint, OpenTelemetry optional | Standard |

### Frontend

SvelteKit 3, Svelte 5 (Runes), TypeScript, Tailwind 4, eigenes Komponenten-Set auf Basis von `bits-ui`,
`openapi-typescript` + `openapi-fetch` für den API-Client, xterm.js (Terminal), CodeMirror 6 (YAML/ENV-Editor),
Paraglide für i18n (Start: Deutsch + Englisch, Einführung mit M1).
Farben, Schriften (Montserrat für Überschriften, Inter für die Oberfläche) und Abstände kommen als Design-Tokens aus [brand.md](brand.md).

### Auslieferung

- Images: `con10er-server` und `con10er-agent`, distroless/Wolfi-basiert, multi-arch (`amd64`, `arm64`).
- Agent-Image enthält `docker` CLI + Compose-Plugin, `restic`; Grype/Trivy werden als Scanner-Container gestartet (immer aktuelle DBs, kein Aufblähen des Agenten).
- Signierte Images (cosign) und SBOM pro Release.

---

## 4. Funktionsmodule

### 4.1 Umgebungen (Hosts)

- Host anlegen → Server erzeugt **einmaliges Enrollment-Token** (TTL 15 min) + fertigen `docker run`/Compose-Schnipsel.
- Agent startet, erzeugt Schlüsselpaar, sendet CSR + Token → Server signiert Client-Zertifikat (interne CA, Laufzeit 90 Tage, automatische Rotation).
- Status: online/offline, Agent-Version, Docker-Version, Ressourcen (CPU, RAM, Disk), Labels/Tags zur Gruppierung.
- Agent-Updates aus der Oberfläche anstoßbar.

### 4.2 Container

- Liste mit Filter/Suche über alle Hosts, Status, Ports, Image, Stack-Zugehörigkeit, Health.
- Aktionen: start, stop, restart, kill, pause, remove, recreate (mit neuem Image), umbenennen.
- Detail: Inspect (aufbereitet + Roh-JSON), Env (Secrets maskiert), Mounts, Netzwerke, Live-Stats.
- **Logs:** Live-Stream über WebSocket, Suche, Zeitfilter, Download; ANSI-Farben.
- **Terminal:** `exec` mit TTY via xterm.js; Shell-Auswahl; eigene Berechtigung `container:exec`;
  Start/Ende im Audit-Log, optional **Session-Aufzeichnung** (asciicast) für regulierte Umgebungen.

### 4.3 Compose-Stacks

- Stack = Compose-Datei(en) + `.env` + Secrets + Ziel-Host. Quelle: *lokal im Server gespeichert* oder *Git*.
- Editor mit YAML-Validierung (compose-go) und Schema-Autovervollständigung.
- **Deploy-Ablauf:** validieren → Diff gegenüber laufendem Zustand anzeigen → an Agent übertragen → `docker compose up -d` → Ergebnis + Log speichern.
- **Deploy-Historie** mit Versionen und **Rollback** auf frühere Revision.
- Aktionen: up, down, restart, pull, update (pull + up), Dienste einzeln neu starten.
- Variablen-Ebenen: global → Host → Stack; Secrets verschlüsselt, beim Deploy nur in den Agenten-Arbeitsordner geschrieben (Rechte 0600).
- Übernahme bestehender Stacks („adopt“) anhand der Compose-Labels auf dem Host.

### 4.4 Git-Deployments & Webhooks

- Repositories mit Zugangsdaten (SSH-Deploy-Key, HTTPS-Token), Branch/Tag, Pfad zur Compose-Datei.
- Auslöser: **Webhook** (GitHub, GitLab, Gitea/Forgejo, generisch mit HMAC-Signatur), **Polling** (Intervall), **manuell**.
- Pro Stack konfigurierbar: automatisch deployen oder nur „Update verfügbar“ melden (Freigabe-Workflow).
- Webhook-Endpunkte mit pro-Stack-Secret, Signaturprüfung, Replay-Schutz, Rate-Limit.
- Git-Fehler, Merge-Konflikte und fehlgeschlagene Deploys → Benachrichtigung + Audit.

### 4.5 Datei- & Volume-Browser

- **Container-Dateien:** über Docker-Archive-API (`GET/PUT /containers/{id}/archive`) – kein Eingriff in den Container nötig.
- **Volumes:** Agent startet kurzlebigen Hilfscontainer (minimales Image, Volume gemountet, standardmäßig *read-only*), liest/schreibt über dessen Archive-API.
- Funktionen: Navigieren, Vorschau, Editieren (Text bis Größenlimit), Upload, Download (Datei/Ordner als tar.gz), Umbenennen, Löschen.
- Schutz: Pfad-Normalisierung, Größenlimits, Schreibrechte getrennt (`volume:read` / `volume:write`), alle Schreibvorgänge im Audit.

### 4.6 Schwachstellen-Scans

- Scanner: **Grype** und **Trivy**, wählbar pro Umgebung; Ausführung auf dem Agenten-Host als Container (Image liegt lokal vor, kein Upload).
- Auslöser: manuell, nach Pull/Deploy, per Zeitplan.
- Ergebnisse normalisiert speichern (CVE, Paket, Version, Fix-Version, Schweregrad, Scanner), SBOM (Syft/CycloneDX) optional.
- Übersicht: pro Image/Stack/Host, Trend, Filter „behebbar“.
- Später: Richtlinien (z. B. Deploy warnen/blockieren bei *Critical* mit Fix), Ausnahmen mit Begründung und Ablaufdatum.

### 4.7 Backups (restic)

- **Ziele (Repositories):** lokal, SFTP, S3-kompatibel, Backblaze B2, restic REST-Server; Passwörter verschlüsselt gespeichert.
- **Quellen:** Volumes, Bind-Mounts eines Stacks, Stack-Konfiguration, **CON10ER-eigene Datenbank**.
- **Hooks:** vor/nach Backup (z. B. Container stoppen, `pg_dump`/`mysqldump` im Container, danach wieder starten).
- **Aufbewahrung:** `forget` mit Richtlinie (daily/weekly/monthly/yearly), `prune`, `check` per Zeitplan.
- **Restore:** Snapshot durchsuchen, einzelne Dateien oder ganzes Volume wiederherstellen – *in place* oder in neues Volume/Pfad.
- Ausführung auf dem Agenten (Daten verlassen den Host nur Richtung Backup-Ziel, nicht über den Server).

### 4.8 Zeitpläne & Jobs

- Einheitlicher **Job-Runner**: Jobtypen Backup, Check/Prune, Scan, Image-Update-Prüfung, Auto-Update, Git-Sync, System-Prune, eigene Befehle (`exec` in Container).
- Cron-Ausdrücke mit Klartext-Vorschau und Zeitzone; Zufalls-Jitter optional.
- Persistente Queue in der DB, Sperren pro Host/Ressource, Retries mit Backoff, Timeouts, Abbruch.
- Job-Historie mit Logs, Dauer, Ergebnis; Benachrichtigung bei Fehler.

### 4.9 Audit-Log

- Jede **ändernde** Aktion (UI, API, Webhook, Zeitplan) und sicherheitsrelevante Lesezugriffe (Secrets anzeigen, Terminal öffnen, Dateien herunterladen).
- Felder: Zeitpunkt, Akteur (User/Token/System/Webhook), Quelle (IP, User-Agent), Aktion, Ressource (Typ, ID, Host), Ergebnis, Vorher/Nachher-Diff (Secrets maskiert), Korrelations-ID.
- **Manipulationsschutz:** Append-only-Tabelle mit Hash-Kette (jeder Eintrag enthält Hash des Vorgängers), Prüffunktion in der Oberfläche.
- Filter, Export (CSV/JSON), Aufbewahrungsrichtlinie, Weiterleitung an Syslog/Webhook/SIEM.

### 4.10 Benachrichtigungen (Querschnitt)

E-Mail (SMTP), Webhook, ntfy, Gotify, Matrix/Slack/Discord/Teams. Regeln: Ereignistyp × Umgebung × Schweregrad → Kanal.

---

## 5. Authentifizierung

| Verfahren | Umsetzung |
|---|---|
| **Lokale Benutzer** | Passwörter mit Argon2id; Passwort-Richtlinie; Sperre/Verzögerung bei Fehlversuchen |
| **TOTP** | RFC 6238, Wiederherstellungscodes (einmalig, gehasht) |
| **WebAuthn / Passkeys** | Als zweiter Faktor **und** als passwortlose Anmeldung; mehrere Schlüssel pro Benutzer |
| **OIDC** | Mehrere Provider; Authorization Code + PKCE; Gruppen-/Rollen-Mapping aus Claims; Just-in-time-Anlage |
| **LDAP / AD** | Bind + Suche, LDAPS/StartTLS, Gruppen-Mapping, periodischer Sync |
| **API-Tokens** | Pro Benutzer oder Dienstkonto, mit Ablaufdatum und eingeschränktem Scope; nur gehasht gespeichert |

**Sitzungen:** serverseitig in der DB, Cookie `HttpOnly; Secure; SameSite=Lax`, Rotation bei Anmeldung/Rechteänderung,
Leerlauf- und absolute Laufzeit, Liste aktiver Sitzungen mit „abmelden“. CSRF-Schutz über Origin-Prüfung + Token.
2FA-Pflicht pro Rolle erzwingbar. Notfall-Admin-Zugang lokal, auch wenn OIDC/LDAP ausfällt.

---

## 6. Autorisierung (RBAC)

### Modell

```
Berechtigung  = <ressource>:<aktion>          z. B. container:exec, stack:deploy, backup:restore
Rolle         = Menge von Berechtigungen
Bindung       = (Benutzer | Gruppe) × Rolle × Geltungsbereich
Geltungsbereich = global | Umgebung | Umgebungs-Tag | Stack (Name/Muster)
```

- **Deny by default**, Rechte sind additiv.
- Gruppen kommen lokal, aus OIDC-Claims oder LDAP-Gruppen.
- Prüfung zentral im Server (Middleware + Service-Schicht); der Agent führt nur aus, was der Server signiert/autorisiert anfordert.
- Listen werden serverseitig gefiltert (man sieht nur, worauf man Rechte hat).

### Vordefinierte Rollen (editierbar, eigene Rollen möglich)

| Rolle | Kurzbeschreibung |
|---|---|
| **Administrator** | Alles inkl. Benutzer, Rollen, Einstellungen |
| **Operator** | Hosts/Container/Stacks betreiben, Backups, Jobs; keine Benutzerverwaltung |
| **Deployer** | Stacks bearbeiten und deployen im zugewiesenen Bereich; kein Terminal |
| **Betrachter** | Nur lesen, keine Secrets, keine Logs-Downloads |
| **Auditor** | Audit-Log und Scan-Ergebnisse lesen und exportieren |

### Beispielhafte Berechtigungen

`environment:{read,create,update,delete,enroll}` · `container:{read,start,stop,remove,exec,logs,files.read,files.write}` ·
`stack:{read,edit,deploy,delete,secrets.read}` · `image:{read,pull,remove,scan}` · `volume:{read,write,delete}` ·
`network:{read,manage}` · `git:{read,manage}` · `backup:{read,manage,run,restore}` · `schedule:{read,manage}` ·
`audit:{read,export}` · `user:manage` · `role:manage` · `settings:manage` · `token:manage`

---

## 7. Agent-Protokoll

1. Agent → Server: `wss://server/agent/connect` mit Client-Zertifikat (mTLS).
2. Über die WebSocket-Verbindung läuft **yamux**; jeder Vorgang ist ein eigener Stream.
3. Server öffnet Streams für Anfragen: `docker.request` (gefilterte Docker-API-Weiterleitung), `compose.run`,
   `exec.attach`, `logs.follow`, `files.*`, `restic.*`, `scan.run`, `stats.subscribe`.
4. **Allowlist im Agenten:** Nur bekannte Operationen; keine generische Shell auf dem Host.
5. Heartbeat (15 s), automatischer Reconnect mit Backoff, Puffern von Events während kurzer Ausfälle.
6. Versionierung: Agent meldet Protokollversion; Server lehnt inkompatible Agenten mit klarer Meldung ab.

---

## 8. Datenmodell (Kern)

| Tabelle | Inhalt |
|---|---|
| `users`, `user_credentials` | Konto, Passwort-Hash, TOTP-Secret (verschl.), WebAuthn-Credentials |
| `groups`, `group_members` | Lokale und synchronisierte Gruppen |
| `roles`, `role_permissions`, `role_bindings` | RBAC inkl. Geltungsbereich |
| `sessions`, `api_tokens` | Sitzungen, Tokens (gehasht) |
| `identity_providers` | OIDC-/LDAP-Konfiguration |
| `environments`, `agent_certs` | Hosts, Agent-Zertifikate, Labels |
| `stacks`, `stack_revisions`, `stack_variables` | Stack-Definition, Versionen, Variablen/Secrets |
| `git_repositories`, `git_credentials`, `webhooks` | Git-Quellen und Webhook-Konfiguration |
| `deployments` | Deploy-Läufe mit Status, Log, Revision |
| `backup_repositories`, `backup_policies`, `backup_runs`, `backup_snapshots` | restic-Ziele, Richtlinien, Läufe |
| `scan_runs`, `vulnerabilities` | Scans und normalisierte Befunde |
| `schedules`, `jobs`, `job_runs` | Zeitpläne, Queue, Historie |
| `notification_channels`, `notification_rules` | Benachrichtigungen |
| `audit_events` | Append-only mit Hash-Kette |
| `settings` | Schlüssel/Wert, versioniert |

---

## 9. Sicherheit (Querschnitt)

- Secrets: Envelope-Verschlüsselung, Master-Key außerhalb der DB, Schlüsselrotation.
- SSRF-Schutz für alle ausgehenden Verbindungen, die Benutzer konfigurieren (Webhooks, Benachrichtigungen, Git, OIDC-Discovery): private Netze nur per Opt-in.
- Strikte CSP, `X-Frame-Options: DENY`, keine Inline-Skripte; HSTS bei HTTPS.
- Rate-Limits: Login, Webhooks, API.
- Warnungen bei riskanten Compose-Optionen (`privileged`, Host-Netz, Socket-Mounts, `cap_add: ALL`).
- Abhängigkeits- und Image-Scans in der CI, reproduzierbare Builds, Lockfiles verpflichtend.
- Threat-Model-Dokument vor 1.0; externer Pentest vor kommerziellem Einsatz.

---

## 10. Betrieb & Installation

CON10ER läuft standardmäßig selbst in Containern. Ein Betrieb als Binary mit systemd bleibt möglich.

| Teil | Als Container (Standard) | Alternativ |
|---|---|---|
| **con10er-server** | Ein Container mit Volume für Datenbank und Schlüssel (`/data`), Port 8080 (HTTP) bzw. 8443 (HTTPS). Mit eingebundenem Docker-Socket übernimmt der eingebaute Agent den lokalen Host. | Go-Binary + systemd, z. B. auf einer VM ohne Docker |
| **con10er-agent** | Ein Container pro Docker-Host mit `/var/run/docker.sock` und dem Stack-Verzeichnis | Go-Binary + systemd direkt auf dem Host |

Minimale Einzel-Installation:

```yaml
services:
  con10er:
    image: ghcr.io/callmetechie/con10er-server:latest
    restart: unless-stopped
    ports: ["8080:8080"]
    volumes:
      - con10er_data:/data
      - /var/run/docker.sock:/var/run/docker.sock
      - /opt/con10er/stacks:/opt/con10er/stacks
volumes:
  con10er_data:
```

### 10.1 Selbstverwaltung

1. **Selbstschutz:** Eigene Container und Stacks tragen das Label `io.con10er.role=server|agent`. Stoppen, Löschen, Neuerstellen und `prune` lassen sie aus oder verlangen eine ausdrückliche Bestätigung mit Warnung.
2. **Selbst-Update:** Ein Container kann sich nicht selbst ersetzen. Ein kurzlebiger Helfer-Container (`con10er-updater`, gleiches Image, anderer Befehl) zieht das neue Image, stoppt den alten Container, startet den neuen mit identischer Konfiguration (Netzwerke, Volumes, Labels, Umgebungsvariablen), wartet auf den Healthcheck und rollt bei Fehlern zurück. Agenten werden vom Server auf dieselbe Weise aktualisiert.
3. **Gleiche Pfade auf Host und im Container:** Compose-Stacks startet der Docker-Daemon des Hosts. Relative Bind-Mounts beziehen sich deshalb auf Host-Pfade. Das Stack-Verzeichnis muss im Container **unter demselben Pfad** eingebunden sein wie auf dem Host (Standard `/opt/con10er/stacks`). Der Agent prüft das beim Start und meldet Abweichungen.
4. **Eigene Datensicherung:** Das Datenvolume des Servers (Datenbank, Schlüssel, Stack-Dateien) ist eine eingebaute Backup-Quelle und standardmäßig aktiv, sobald ein Backup-Ziel eingerichtet ist. Der Master-Key wird gesondert exportiert und nie im selben Backup abgelegt.

### 10.2 Absicherung

- Zugriff auf den Docker-Socket entspricht Root-Rechten auf dem Host. Der Agent nutzt deshalb nur eine Allowlist von Operationen (siehe Abschnitt 7).
- Container laufen als Nicht-Root-Benutzer; der Socket-Zugriff erfolgt über die Gruppen-ID des Sockets (automatisch erkannt).
- Unterstützt werden außerdem **Rootless Docker** und ein **Socket-Proxy** mit eingeschränkten Endpunkten (mit entsprechend reduziertem Funktionsumfang).
- Read-only-Root-Dateisystem, `no-new-privileges`, keine zusätzlichen Capabilities.

### 10.3 Images

- `con10er-server` und `con10er-agent`, je für `amd64` und `arm64` (z. B. Raspberry Pi).
- Schlanke Basis (distroless/Wolfi), signiert mit cosign, SBOM je Release, Veröffentlichung über GitHub Container Registry.
- Der Agent bringt `docker` CLI mit Compose-Plugin und `restic` mit. Grype und Trivy startet er bei Bedarf als eigene Container.
- Healthcheck-Endpunkte `/healthz` (lebt) und `/readyz` (bereit: DB erreichbar, Migrationen aktuell).

---

## 11. Repository-Struktur

```
con10er/
├── api/openapi.yaml            # API-Vertrag (Quelle der Wahrheit)
├── cmd/
│   ├── con10er-server/
│   └── con10er-agent/
├── assets/brand/              # Logos (SVG)
├── internal/
│   ├── server/                 # HTTP, Middleware, Handler (generiert + Implementierung)
│   ├── auth/                   # local, totp, webauthn, oidc, ldap, sessions, tokens
│   ├── rbac/
│   ├── audit/
│   ├── agenthub/               # Tunnel-Server, Stream-Routing
│   ├── agent/                  # Agent-Logik (docker, compose, files, restic, scan)
│   ├── stacks/  gitsync/  backups/  scans/  jobs/  notify/
│   ├── store/                  # sqlc-Code, Migrationen (sqlite/, postgres/)
│   └── crypto/
├── web/                        # SvelteKit-App
├── deploy/                     # Compose-Beispiele, systemd-Units
├── docs/                       # Konzept, ADRs, Handbuch
└── .github/workflows/
```

---

## 12. Roadmap (Meilensteine)

| # | Meilenstein | Inhalt | Ergebnis |
|---|---|---|---|
| **M0** | Fundament | Repo, CI (lint, test, build), OpenAPI-Pipeline, DB + Migrationen, Konfiguration, Logging, SPA-Grundgerüst | Leere App startet, Healthcheck |
| **M1** | Erster Nutzen | Lokale Benutzer + Sitzungen, Audit-Grundgerüst, lokaler Socket, Container-Liste/Aktionen, Logs live | Einzelhost bedienbar |
| **M2** | Multi-Host | Agent, Enrollment, mTLS-Tunnel, Host-Übersicht, Live-Stats, **Terminal** | Mehrere Hosts |
| **M3** | Stacks | Compose-Editor, Validierung, Deploy, Historie, Rollback, Variablen/Secrets, Images/Netzwerke/Volumes-Listen | Stacks betreiben |
| **M4** | Zugriffskontrolle | RBAC komplett, Gruppen, API-Tokens, TOTP, WebAuthn | Teamfähig |
| **M5** | Git | Git-Quellen, Webhooks, Polling, Auto-Deploy/Freigabe | GitOps-light |
| **M6** | Jobs & Scans | Job-Runner, Zeitpläne, Grype/Trivy, Image-Update-Prüfung, Benachrichtigungen | Automatisierung |
| **M7** | Backups | restic-Ziele, Richtlinien, Hooks, Restore | Datensicherung |
| **M8** | Dateien | Container- und Volume-Browser | Komfort |
| **M9** | Enterprise-Login | OIDC, LDAP/AD, Gruppen-Sync, 2FA-Pflicht | Firmen-Einsatz |
| **M10** | Release 1.0 | Härtung, Threat-Model, Doku, Upgrade-Pfad, signierte Images | Produktiv |

Das Audit-Log wird ab M1 mitgeschrieben, damit spätere Module keine Lücken haben.

---

## 13. Offene Entscheidungen

1. **Was genau soll anders sein als bei Dockhand?** (Zielgruppe, Bedienkonzept, Mandantenfähigkeit, Integration in andere Produkte) – beeinflusst Prioritäten der Roadmap.
2. **Lizenz- und Vertriebsmodell:** privat, Open Source (AGPL/Apache) oder kommerziell mit Lizenzprüfung (z. B. Editionen Community/Pro).
3. **Mandantenfähigkeit:** Sollen mehrere Organisationen/Kunden strikt getrennt auf einer Instanz laufen? (Wenn ja: `tenant_id` von Anfang an im Datenmodell.)
4. **Weitere Orchestratoren:** nur Docker/Compose, oder später Swarm/Podman/Kubernetes? (Beeinflusst Abstraktion im Agenten.)
5. **Datenbank-Standard:** SQLite als Default reicht für die meisten Installationen; PostgreSQL für HA (mehrere Server-Instanzen) ab wann?
6. **Markenrecherche:** Name „CON10ER“ steht fest; vor öffentlichem Auftritt Marken- und Domainprüfung.
