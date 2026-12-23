# CON10ER – Konzept & Architektur

> **CON10ER – Container management, simplified.** Stand: 08.12.2026, Entwurf v0.2 (neu: KI-Assistent, Host-Terminal, ausführlicher Stack-Editor).
> Ein selbst gehosteter Dienst zur Verwaltung von Docker-Hosts, Containern und Compose-Stacks.
> Markenauftritt und Designvorgaben: [brand.md](brand.md).

---

## 1. Ziel und Abgrenzung

CON10ER ist eine Weboberfläche plus API, mit der ein Team **mehrere Docker-Hosts** zentral verwaltet:
Container, Compose-Stacks, Git-Deployments, Terminal und Logs, Dateien und Volumes,
Schwachstellen-Scans, Backups, Zeitpläne und auf Wunsch ein KI-Assistent – abgesichert durch ein **feingranulares RBAC** und ein **lückenloses Audit-Log**.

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
| **con10er-server** | API, Auth, RBAC, Datenbank, Scheduler, Git-Sync, Webhooks, Audit, Benachrichtigungen, Freigaben und MCP-Endpunkt für KI-Assistenten. Liefert die Oberfläche als eingebettete statische Dateien aus (`embed.FS`). |
| **con10er-agent** | Läuft auf jedem Docker-Host (als Container mit Socket-Mount oder als systemd-Dienst). Führt Docker-, Compose-, Datei-, Scan- und Backup-Operationen lokal aus. Baut die Verbindung zum Server selbst auf. |
| **Lokaler Modus** | Für Einzel-Installationen enthält der Server einen eingebauten Agenten, der direkt auf `/var/run/docker.sock` geht. Gleicher Code-Pfad wie der Remote-Agent. |
| **Web-UI** | SvelteKit 3 + Svelte 5, `adapter-static` (SPA), Tailwind 4, xterm.js, CodeMirror 6. Typisierter API-Client aus OpenAPI generiert. |

### 2.2 Verbindungsarten zu Hosts

1. **Agent (Standard, empfohlen):** ausgehende WSS-Verbindung, mTLS mit vom Server signiertem Zertifikat, Multiplexing via `yamux`. Funktioniert hinter NAT.
2. **Lokaler Socket:** nur der Host, auf dem der Server läuft.
3. **Direkt Docker-TCP mit TLS (seit M20):** für Bestandsumgebungen ohne Agent; Dateien und Backups laufen über Hilfscontainer, Host-Statistik und Host-Terminal fehlen.
4. **Podman (seit M20):** über den Agenten, den Podman-Socket auf dem Server oder TCP mit TLS; Podman spricht eine Docker-kompatible API.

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
| DB-Zugriff | `goose`-Migrationen (je Dialekt ein Ordner) und handgeschriebenes, portables SQL in `internal/store` (Platzhalter werden für PostgreSQL umgeschrieben); Zeitstempel als Unix-Mikrosekunden | Kein ORM-Overhead; `sqlc` wurde in M1 verworfen, weil es pro Dialekt eigenen Code erzeugen würde |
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
- Optional ein **Host-Terminal** pro Host (siehe 4.11), standardmäßig aus.

### 4.2 Container

- Liste mit Filter/Suche über alle Hosts, Status, Ports, Image, Stack-Zugehörigkeit, Health.
- Aktionen: start, stop, restart, kill, pause, remove, recreate (mit neuem Image), umbenennen.
- Detail: Inspect (aufbereitet + Roh-JSON), Env (Secrets maskiert), Mounts, Netzwerke, Live-Stats.
- **Logs:** Live-Stream über WebSocket, Suche, Zeitfilter, Download; ANSI-Farben.
- **Terminal:** `exec` mit TTY via xterm.js; Shell-Auswahl; eigene Berechtigung `container:exec`;
  Start/Ende im Audit-Log, optional **Session-Aufzeichnung** (asciicast) für regulierte Umgebungen.

### 4.3 Compose-Stacks

- Stack = Compose-Datei(en) + `.env` + Secrets + Ziel-Host. Quelle: *lokal im Server gespeichert* oder *Git*.
- Aktionen: up, down, restart, pull, update (pull + up), Dienste einzeln neu starten.
- Variablen-Ebenen: global → Host → Stack; Secrets verschlüsselt, beim Deploy nur in den Agenten-Arbeitsordner geschrieben (Rechte 0600).
- Übernahme bestehender Stacks („adopt“) anhand der Compose-Labels auf dem Host.

**Umsetzung in M3:** Der Server führt das offizielle `docker-compose` aus (im Server-Image enthalten). Für entfernte
Hosts stellt er pro Agent einen privaten Unix-Socket bereit, der über den Tunnel zur Docker-API des Hosts führt; so
braucht der Agent keine eigene Compose-Logik. Dateien werden pro Vorgang in ein privates Temp-Verzeichnis geschrieben und
danach gelöscht. **Secrets** liegen AES-256-GCM-verschlüsselt in der Datenbank und gehen ausschließlich als
Umgebungsvariablen an den Compose-Prozess (Verwendung als `${NAME}`), nie auf die Platte; Werte werden in Ausgaben
geschwärzt. Relative Pfade zeigen auf dem Ziel-Host auf `CON10ER_STACKS_HOST_DIR/<stack>`. Abweichungen vom Konzept
in M3: ein gemeinsamer Entwurf pro Stack (mit Versionsprüfung) statt mehrerer Entwürfe pro Benutzer; Variablen nur auf
Stack-Ebene (globale/Host-Ebene folgt); Builds (`build:`) werden nicht unterstützt; die Deploy-Vorschau nutzt
`docker compose up --dry-run`.

#### Stack-Editor (YAML direkt bearbeiten)

- **Code-Editor** (CodeMirror 6) für `compose.yaml`, eigene Reiter für `.env` und Secrets; Zeilennummern, Syntaxfarben, Einrückungshilfe, Formatieren, Suchen/Ersetzen, Tastenkürzel (Speichern, Prüfen).
- **Prüfung beim Tippen:** YAML-Syntax, Compose-Schema (compose-go), Autovervollständigung aus dem Schema, fehlende Variablen, Sicherheitshinweise direkt an der Zeile (`privileged`, Host-Netz, Socket-Mounts, `cap_add: ALL`, Ports ohne Bind-Adresse).
- **Secrets im Editor:** Werte werden nie im YAML angezeigt, nur Verweise (`${NAME}`); Anzeigen eines Werts braucht `stack:secrets.read` und steht im Audit-Log.
- **Speichern ≠ Deployen:** Speichern legt einen Entwurf an. Mehrere Entwürfe pro Benutzer möglich; gleichzeitiges Bearbeiten wird erkannt (Versionsprüfung, Hinweis „wurde inzwischen geändert“ mit Zusammenführen).
- **Deploy-Vorschau:** validieren → Text-Diff gegenüber der aktiven Revision und **Plan** gegenüber dem laufenden Zustand (welche Dienste werden neu erstellt, neu gestartet, bleiben unverändert; geschätzte Ausfallzeit) → optional automatisches Backup betroffener Volumes → an Agent übertragen → `docker compose up -d` → Healthchecks abwarten → Ergebnis + Log speichern.
- **Revisionen:** jede deployte Version mit Autor (Benutzer, Token, Assistent, Webhook), Zeitpunkt und Kommentar; Vergleich beliebiger Revisionen; **Rollback** mit einem Klick, optional automatisch bei fehlgeschlagenem Healthcheck.
- **Grafische Ansicht** (lesend, später bearbeitbar): Dienste, Abhängigkeiten, Ports, Volumes und Netzwerke als Übersicht.
- **Stacks aus Git:** Änderungen im Editor werden wahlweise als Commit (eigener Branch + Pull-/Merge-Request oder direkt) zurückgeschrieben oder als **lokale Abweichung** markiert, die beim nächsten Git-Sync sichtbar gemeldet und nicht still überschrieben wird.

### 4.4 Git-Deployments & Webhooks

- Repositories mit Zugangsdaten (SSH-Deploy-Key, HTTPS-Token), Branch/Tag, Pfad zur Compose-Datei.
- Auslöser: **Webhook** (GitHub, GitLab, Gitea/Forgejo, generisch mit HMAC-Signatur), **Polling** (Intervall), **manuell**.
- Pro Stack konfigurierbar: automatisch deployen oder nur „Update verfügbar“ melden (Freigabe-Workflow).
- Webhook-Endpunkte mit pro-Stack-Secret, Signaturprüfung, Replay-Schutz, Rate-Limit.
- Git-Fehler, Merge-Konflikte und fehlgeschlagene Deploys → Benachrichtigung + Audit.

**Umsetzung in M5 (Backend):**

- Datenmodell: `git_credentials` (HTTPS-Token/Passwort oder SSH-Schlüssel, AES-256-GCM-verschlüsselt mit dem
  Server-Schlüssel, öffentlicher Schlüssel und gepinnte Host-Schlüssel im Klartext) und `stack_git` (eine Git-Quelle
  pro Stack mit Ref, Pfaden, Auto-Deploy, Polling-Intervall, verschlüsseltem Webhook-Secret und Sync-Zustand:
  zuletzt gesehener, übernommener, deployter und wegen lokaler Änderungen zurückgehaltener Commit). Statt
  `git_repositories`/`webhooks` als eigene Tabellen gehört die Quelle zum Stack; ein Repository für mehrere Stacks
  wird pro Stack eingetragen.
- Abruf mit go-git: flacher Klon in den Speicher, nur Compose-Datei und optional `.env` (je max. 512 KiB); Polling
  fragt erst nur die Refs ab (wie `git ls-remote`) und lädt nur bei neuem Commit. SSH-Host-Schlüssel lassen sich
  pinnen; ohne Pin wird jeder akzeptiert (Hinweis in der Oberfläche nötig). Schlüssel mit Passphrase werden nicht
  unterstützt; SSH-Schlüssel kann der Server erzeugen (Ed25519).
- **Lokale Abweichung:** Der Server merkt sich SHA-256 von Compose-Datei und `.env` des Entwurfs nach jedem Abgleich.
  Weicht der Entwurf davon ab, überschreibt ein Abgleich ihn nicht (409 `local_changes`, automatische Auslöser
  vermerken `pendingCommit` und einen Fehlertext); erst `force` überschreibt. Zurückschreiben als Commit/PR folgt
  später. Die `.env` zählt nur, wenn sie aus dem Repository kommt (`envPath`); sonst bleibt sie lokal. Stack-Secrets
  wirken unverändert als `${NAME}`.
- **Freigabe:** Webhooks und Polling aktualisieren den Entwurf; deployt wird automatisch nur mit `autoDeploy`, sonst
  bleibt es beim Hinweis „Entwurf weicht von aktiver Revision ab“ und einer bewussten Freigabe (Deploy bzw.
  `POST …/git/apply`). Ein Auto-Deploy wird pro Commit einmal gestartet; scheitert er vor dem Start (z. B. ungültige
  Compose-Datei, Stack belegt), versucht der Poller es beim nächsten fälligen Abruf erneut.
- **Webhooks** unter `/hooks/git/{stackId}` außerhalb von `/api/v1` (keine Sitzung, kein CSRF-Schutz nötig):
  Signaturprüfung (GitHub, Gitea/Forgejo, GitLab, generisch mit Zeitstempel), Replay-Schutz über die Delivery-ID
  (24 h, im Speicher), Rate-Limit global und pro Stack, Antwort sofort mit 202, Arbeit im Hintergrund – pro Stack
  läuft höchstens ein Git-Auftrag, weitere Zustellungen werden zu einem Nachlauf zusammengefasst. Unbekannte Stacks
  und Stacks ohne Secret antworten gleich (404, mit einer Prüfung gegen ein Zufalls-Secret).
- **SSRF:** Repository-Hosts, die auf private, Loopback-, Link-Local- oder CGNAT-Adressen auflösen, werden bei der
  Konfiguration und vor jedem Abruf abgelehnt (`CON10ER_GIT_ALLOW_PRIVATE=true` erlaubt sie). Die Prüfung geschieht
  vor dem Verbindungsaufbau; DNS-Rebinding zwischen Prüfung und Verbindung ist damit nicht ausgeschlossen (folgt mit
  dem gemeinsamen Netzwerkschutz).
- Berechtigungen `git:read` und `git:manage` (Geltungsbereich Umgebung); Zugangsdaten verwalten und einem Stack
  zuweisen nur mit globalem `git:manage`. Vorhandene vordefinierte Rollen erhalten die neuen Rechte per Migration.
- Noch offen: Benachrichtigungen (folgen mit dem Benachrichtigungs-Meilenstein), Oberfläche, Zurückschreiben von
  Editor-Änderungen als Commit/PR, mehrere Compose-Dateien pro Stack.

### 4.5 Datei- & Volume-Browser

- **Container-Dateien:** über Docker-Archive-API (`GET/PUT /containers/{id}/archive`) – kein Eingriff in den Container nötig.
- **Volumes:** Agent startet kurzlebigen Hilfscontainer (minimales Image, Volume gemountet, standardmäßig *read-only*), liest/schreibt über dessen Archive-API.
- Funktionen: Navigieren, Vorschau, Editieren (Text bis Größenlimit), Upload, Download (Datei/Ordner als tar.gz), Umbenennen, Löschen.
- Schutz: Pfad-Normalisierung, Größenlimits, Schreibrechte getrennt (`volume:read` / `volume:write`), alle Schreibvorgänge im Audit.

**Umsetzung in M8:**

- Paket `internal/files` arbeitet ausschließlich über die Archiv-API (`HEAD/GET/PUT /containers/{id}/archive`) sowie
  Container anlegen/starten/warten/entfernen und Volume-Inspect – genau die Aufrufe, die die Allowlist des Agenten
  durchlässt. Der Server spricht also lokale und entfernte Hosts gleich an; der Agent braucht keine eigene
  Datei-Logik. In Containern wird nichts ausgeführt (kein `exec`-basiertes `ls`), deshalb gehen Listen und Lesen auch
  bei gestoppten Containern.
- **Volumes:** kurzlebiger Hilfscontainer aus `CON10ER_FILES_HELPER_IMAGE` (Standard `busybox:1.37`) mit dem Volume
  unter `/v`: ohne Netz, schreibgeschütztes Root-Dateisystem, `no-new-privileges`, alle Capabilities entzogen, Label
  `io.con10er.helper=files`. Für Lesen, Schreiben und Upload wird er nur angelegt, nie gestartet (Lesen bindet das
  Volume nur lesend ein). Löschen und Umbenennen starten ihn einmal mit `rm -rf --` bzw. `mv --` (argv, keine Shell);
  in Containern gibt es beides nicht (`409 unsupported`). Fehlt das Image, lädt der Server es beim ersten Zugriff pro
  Umgebung (auditiert als `file.helper.pull`, Fehler `503 helper_image_missing`). Reste räumt der Server beim Start und
  alle 10 Minuten auf allen verbundenen Hosts weg (älter als 30 Minuten).
- **Auflisten** hat in der Archiv-API keine eigene Operation: Gelesen wird der Tar-Strom des ganzen Teilbaums, von dem
  nur die Kopfdaten der ersten Ebene ausgewertet werden. Nach 1000 Einträgen (höchstens 5000) oder 64 MiB Datenstrom
  bricht die Liste ab und meldet `truncated`.
- **Pfade und Links:** Pfade werden normalisiert, `..` über die Wurzel abgelehnt (`invalid_path`). Ein symbolischer
  Link wird nie überschrieben; in Volumes wird jedes übergeordnete Verzeichnis geprüft (Link → `symlink`), in Containern
  löst Docker Links im Elternpfad innerhalb des Container-Dateisystems auf. Ersetzte Dateien behalten
  Besitzer und (ohne Angabe) Rechte, neue erben den Besitzer des Verzeichnisses.
- **Grenzen:** Editor liest bis 1 MiB (UTF-8-Text direkt, sonst Base64 mit `binary`), Schreiben bis 5 MiB, Upload bis
  `CON10ER_FILES_MAX_UPLOAD` (Standard 512 MiB) pro Anfrage; Uploads werden vollständig unter `<DATA_DIR>/spool`
  zwischengespeichert, bevor sie an Docker gehen, damit ein abgebrochener Upload keine halbe Datei hinterlässt.
  Verzeichnisse werden als `.tar.gz` beim Senden komprimiert; Dateinamen stehen nach RFC 6266/5987 im
  `Content-Disposition`. `CON10ER_FILES_READ_ONLY=true` sperrt serverweit alle Änderungen.
- **Endpunkte:** JSON unter `…/containers/{id}/files` und `…/volumes/{name}/files` (Liste, `stat`, `content`,
  `mkdir`, `rename`, `DELETE`) im OpenAPI; Download und Upload sind Streaming-Handler außerhalb des generierten
  Servers, aber unter `/api/v1` mit derselben Anmeldung und demselben Cross-Origin-Schutz. Downloads mit
  `Sec-Fetch-Site: cross-site` werden abgewiesen.
- **Rechte:** `file:read` und `file:write` statt `container:files.*` bzw. `volume:read`/`volume:write`, beide mit Geltungsbereich Umgebung.
  Operator erhält beide, Deployer `file:read`; Viewer, Auditor und Assistent bekommen keinen Dateizugriff, weil Dateien
  Secrets enthalten können (Migration `00011` für vorhandene Installationen).
- **Audit:** `file.read` (Inhalt im Editor geöffnet – wie ein Download ein sicherheitsrelevanter Lesezugriff),
  `file.download`, `file.write` (Pfad, Größe, Rechte; nie der Inhalt), `file.upload` (pro Datei), `file.mkdir`,
  `file.rename`, `file.delete`, jeweils mit Ergebnis.
- Oberfläche: Reiter „Dateien“ im Container, „Durchsuchen“ bei Volumes; Brotkrumen und Pfadeingabe, Sortierung,
  Tastaturbedienung, CodeMirror-Editor (YAML/JSON), Upload per Drag & Drop mit Fortschritt, Download, Ordner/Datei
  anlegen, Umbenennen/Löschen in Volumes.
- Noch offen: Rechte und Besitzer ändern, Kopieren zwischen Container und Volume, Suche im Dateibaum.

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

**Umsetzung in M7:**

- **Ausführung:** restic läuft als kurzlebiger Helfer-Container (`CON10ER_RESTIC_IMAGE`, Standard
  `restic/restic:0.18.1`, Label `io.con10er.helper=restic`) über den Docker-Client der Umgebung – lokal über den Socket,
  entfernt über den Docker-Proxy des Agenten, der die nötigen Aufrufe (Create, Attach, Wait, Kill, Archiv-Upload,
  Volumes, Image-Pull) ohnehin erlaubt. Es gibt keinen eigenen Agent-Befehl; die Daten fließen vom Host direkt zum Ziel.
  `internal/restic` kennt dafür eine `Executor`-Schnittstelle (lokaler Prozess oder Container), `internal/backup` den
  Container-Executor, Hooks und Tags. Volumes liegen schreibgeschützt unter `/data/<volume>`, ein lokales Ziel wird
  unter seinem eigenen Pfad eingebunden, die Compose-Datei eines Stacks kommt per Archiv-Upload nach
  `/stack/<name>/compose.yaml`, der Cache in das Volume `con10er-restic-cache`. Capabilities: alle entfernt, nur
  `DAC_READ_SEARCH`/`DAC_OVERRIDE` (Restore zusätzlich `CHOWN`, `FOWNER`, `FSETID`); `no-new-privileges`, Log-Treiber
  `none`. Geheimnisse nur als Umgebungsvariablen des Containers. Abbruch: `SIGINT`, nach 30 s `SIGKILL`, Container
  wird immer entfernt. Läuft der Agent mit `CON10ER_AGENT_DENY_PRIVILEGED`, bleibt das erlaubt (kein privilegierter
  Modus, kein Socket, kein `/`).
- **Tabellen (Migration 00012):** `backup_repositories` (Art, öffentliche Konfiguration als JSON, Secrets und
  Passwort getrennt verschlüsselt mit eigener AAD, optional gebundener Host, Status von Init/Prüfung),
  `backup_policies` (Host, Ziel, Quellen, Tags, Ausschlüsse, Hooks, Aufbewahrung, letzter Lauf/Job/Snapshot) und
  `backup_snapshots` (Cache der Snapshot-Liste je Ziel, aus Tags abgeleitet Richtlinie und Host). Eine eigene
  `backup_runs`-Tabelle gibt es nicht: Läufe sind Jobs (`jobs`/`job_runs`) der Typen `backup`, `backup_check`,
  `backup_prune` und `backup_restore`; Sperrschlüssel `backup-repo:<id>` bzw. `volume:<env>:<volume>`.
- **Rechte:** `backup:read`, `backup:run`, `backup:manage`, `backup:restore` (alle auch pro Umgebung bindbar; Ziele
  anlegen/ändern braucht `backup:manage` global, weil Ziele globale Objekte sind). Vordefiniert: Operator alle,
  Betrachter/Auditor/Deployer lesen, Assistent liest und startet. Hooks in Richtlinien verlangen beim Anlegen
  zusätzlich die Rechte der Aktion (`container:exec`, `container:stop`/`container:start`), damit `backup:manage` nicht
  zum Umweg für Befehle in Containern wird. Jeder Restore wird auditiert (`backup.restore`).
- **Ablauf einer Sicherung:** Quellen auflösen → Vorher-Hooks (Abbruch beim ersten Fehler) → `restic backup` mit Tags
  `con10er`, `policy:<id>`, `env:<id>`, `volume:<name>`/`stack:<name>` und Umgebungsname als Host → Nachher-Hooks
  laufen immer, von Hooks gestoppte Container werden immer wieder gestartet → `forget` mit der Aufbewahrung, beschränkt
  auf `policy:<id>`, optional `--prune` → Snapshot-Cache neu lesen → Benachrichtigung `backup.succeeded` /
  `backup.failed`. `forget` gruppiert wie restic nach Host und Pfaden; ändert sich die Volume-Liste eines Stacks,
  beginnt eine neue Gruppe.
- **Restore:** in ein neues Volume (bei Fehler wieder entfernt) oder in place nur mit `confirm`, optional mit Stoppen
  der Container, die das Volume nutzen; `restic restore <id>:<sourcePath>` nach `/restore`, `includes` relativ dazu.
- **SSRF:** S3-/REST-Hosts werden mit `netguard` geprüft (privat/Loopback/Link-Local gesperrt, außer
  `CON10ER_BACKUP_ALLOW_PRIVATE` oder `CON10ER_BACKUP_ALLOW_HOSTS`). Das ist nur nach bestem Bemühen: Die Verbindung
  baut restic auf dem Docker-Host auf, dessen DNS und Netz anders sein können als die des Servers.
- **Abweichungen / offen:** SFTP fehlt (SSH-Schlüssel und `known_hosts` im Container); Bind-Mounts von Stacks werden
  nicht gesichert; die **Sicherung der CON10ER-eigenen Datenbank** ist offen (bei SQLite bräuchte es einen
  konsistenten Abzug per `VACUUM INTO` auf dem Server-Host, bei PostgreSQL `pg_dump` – beides passt nicht zum Modell
  „restic auf dem Ziel-Host“ und folgt später). Wird der Ort eines Ziels geändert, bleibt sein Init-Status stehen, bis
  ein Test ihn neu setzt. Migration 00012 folgt auf 00011 (M8); goose wendet Migrationen nur in Reihenfolge an.

### 4.8 Zeitpläne & Jobs

- Einheitlicher **Job-Runner**: Jobtypen Backup, Check/Prune, Scan, Image-Update-Prüfung, Auto-Update, Git-Sync, System-Prune, eigene Befehle (`exec` in Container).
- Cron-Ausdrücke mit Klartext-Vorschau und Zeitzone; Zufalls-Jitter optional.
- Persistente Queue in der DB, Sperren pro Host/Ressource, Retries mit Backoff, Timeouts, Abbruch.
- Job-Historie mit Logs, Dauer, Ergebnis; Benachrichtigung bei Fehler.

### 4.9 Audit-Log

- Jede **ändernde** Aktion (UI, API, Webhook, Zeitplan) und sicherheitsrelevante Lesezugriffe (Secrets anzeigen, Terminal öffnen, Dateien herunterladen).
- Felder: Zeitpunkt, Akteur (User/Token/System/Webhook), Quelle (IP, User-Agent), Aktion, Ressource (Typ, ID, Host), Ergebnis, Vorher/Nachher-Diff (Secrets maskiert), Korrelations-ID.
- **Manipulationsschutz:** Append-only-Tabelle mit Hash-Kette (jeder Eintrag enthält Hash des Vorgängers), Prüffunktion in der Oberfläche.
- **Persönliche Daten** (Name, E-Mail, IP, User-Agent, betroffene Personen) liegen getrennt in `audit_personal`. Die Kette enthält nur `HMAC-SHA256(Salz, Daten)` mit zufälligem Salz je Teil; gelöscht werden Klartext und Salz zusammen (`internal/store/audit_personal.go`). Was je Aktion persönlich ist, steht dort in einer Liste; `TestAuditActions` verlangt sie für jede neue Aktion. Der Server gibt sie nur verdeckt aus, vollständig nur mit `audit:reveal` und eigenem Audit-Eintrag.
- Filter, Export (CSV/JSON), Aufbewahrungsrichtlinie, Weiterleitung an Syslog/Webhook/SIEM.

### 4.10 Benachrichtigungen (Querschnitt)

E-Mail (SMTP), Webhook, ntfy, Gotify, Matrix/Slack/Discord/Teams. Regeln: Ereignistyp × Umgebung × Schweregrad → Kanal.

**Umsetzung in M6 (Backend; betrifft 4.6, 4.8 und 4.10):**

- **Job-Runner** (`internal/jobs`): Warteschlange in `jobs` (Status, Versuche, `run_after`, Sperrschlüssel, Ergebnis
  als JSON, Abbruch-Wunsch), ein Eintrag pro Versuch in `job_runs` (Status, Protokoll bis 256 KiB, Fehler). Ein
  Verteiler holt fällige Jobs (Wecken beim Anlegen, sonst alle 5 s) und startet sie bis zur Worker-Grenze; Jobs mit
  belegtem Sperrschlüssel bleiben liegen, bis der Schlüssel frei ist. Wiederholung mit Pause Basis·2^(n−1) bis
  höchstens 30 min; Fehler, die als endgültig markiert sind, und Panics beenden sofort. Zeitlimit je Typ.
  Beim Start werden laufende Jobs (und Scans) als fehlgeschlagen markiert, nicht neu gestartet – eine halbe
  Ausführung (Deploy, Prune) noch einmal zu starten wäre riskanter als ein sichtbarer Fehler.
- **Erweiterbar:** Typen registrieren sich mit `registerJobKind` (Name, Beschreibung, Berechtigungen abhängig vom Ziel,
  Prüfung/Normalisierung des Ziels inklusive Sperrschlüssel, Handler, Zeitlimit, Versuche, Pause); intern liegt
  darunter `jobs.Runner.Register(jobs.Type{…})`. M7 hängt `backup`, `backup_check`, `backup_prune`, `backup_restore` so an.
  Job-Ziele enthalten keine Geheimnisse (Job-Tabelle und API zeigen sie im Klartext); Protokolle lassen sich mit
  `Run.Redact` gegen bekannte Werte schützen.
- **Zeitpläne:** `schedules` mit Cron, Zeitzone, Jitter (fester Versatz aus der ID), `next_run_at`, letztem Job. Der
  Scheduler schläft bis zum nächsten Termin, höchstens 15 s, und wird bei Änderungen geweckt. Überfällige Termine
  laufen nach einem Neustart einmal; der nächste Termin wird ab „jetzt“ berechnet (kein Nachholen). Läuft der Job
  des letzten Termins noch, wird übersprungen. Wer einen Zeitplan anlegt oder ändert, braucht die Rechte des Job-Typs
  für die Umgebung; ausgeführt wird später mit Akteur `system`/`scheduler`.
- **Scans:** `scan_runs` (Image, Image-ID, Digest, Scanner und -Version, DB-Version, Zählwerte, Zusammenfassung als
  JSON) und `vulnerabilities` (normalisierte Befunde mit Rang der Schwere für Filter). Der Scanner läuft als Container
  über dieselbe Docker-Verbindung wie alles andere (beim Agenten über dessen Allowlist), der Datenbank-Cache liegt in
  einem Volume. Pro Host läuft höchstens ein Scan-Job gleichzeitig. SBOM, Trends und Richtlinien folgen später.
- **Image-Update-Prüfung:** `image_update_checks` (letztes Ergebnis je Umgebung und Image, inklusive des Digests, für
  den zuletzt benachrichtigt wurde). Nur `HEAD` auf das Manifest; anonyme Token der Registry werden geholt,
  gespeicherte Registry-Zugangsdaten gibt es noch nicht (private Registries liefern daher `error`).
- **Benachrichtigungen:** `notification_channels` (öffentliche Einstellungen als JSON, geheime Felder AES-256-GCM-
  verschlüsselt mit der Kanal-ID als zusätzlichen Daten, Liste der gesetzten Secret-Felder, letzter
  Zustellzeitpunkt und -fehler) und `notification_rules` (Ereignismuster, Umgebungen, Mindestschwere). Ereignisse
  werden asynchron verteilt (höchstens 8 Zustellungen gleichzeitig); jede Verbindung geht über den gemeinsamen
  Netzwerkschutz (`internal/netguard`: Prüfung jeder aufgelösten Adresse beim Verbindungsaufbau, damit auch gegen
  DNS-Rebinding).
- Berechtigungen `job:read`, `job:manage`, `scan:read`, `scan:run` (Geltungsbereich Umgebung) und
  `notification:read`, `notification:manage` (global). Bestehende vordefinierte Rollen erhalten sie per Migration.
- **Abweichungen vom Konzept:** Keine eigene Tabelle für Zustellungen – das Ergebnis der letzten Zustellung steht am
  Kanal, Fehler zusätzlich im Server-Log. Sperren und Worker-Grenze gelten pro Server-Prozess (mehrere Server gegen
  eine Datenbank würden Jobs zwar nicht doppelt holen, Sperren aber nicht teilen). Auto-Update deployt die aktive
  Revision mit frischen Images, nicht den Entwurf. `container_exec` nimmt nur eine Argumentliste ohne Shell und ohne
  Umgebungsvariablen. Regeln für Umgebungen werden im Server ausgewertet (Umgebungs-IDs sind Texte).
- Noch offen: Oberfläche, Registry-Zugangsdaten, SBOM, Scan-Richtlinien und Ausnahmen, Benachrichtigungs-Vorlagen,
  verteilte Sperren für mehrere Server-Instanzen.

### 4.11 Host-Terminal (optional)

Eine Shell direkt auf dem Docker-Host, für Wartung, die nicht über Docker geht (Pakete, Speicherplatz, Netzwerk, Docker-Daemon selbst).
Weil eine Host-Shell volle Kontrolle über den Host bedeutet, ist sie **standardmäßig aus** und doppelt abgesichert:

1. **Freischaltung auf dem Host selbst:** Der Agent bietet die Funktion nur an, wenn sie lokal erlaubt ist (`CON10ER_AGENT_HOST_SHELL=true` bzw. Eintrag in der Agent-Konfiguration). Ein kompromittierter oder falsch bedienter Server kann sie also nicht aus der Ferne einschalten.
2. **Freischaltung im Server:** pro Host in den Einstellungen, nur durch Administratoren, mit Audit-Eintrag.
3. **Eigene Berechtigung `host:shell`**, in keiner vordefinierten Rolle enthalten (auch nicht Administrator); muss ausdrücklich pro Host oder Host-Tag gebunden werden.
4. **Erneute Bestätigung beim Öffnen:** zweiter Faktor (WebAuthn/TOTP) nicht älter als 5 Minuten; optional **Vier-Augen-Prinzip** (zweite Person gibt die Sitzung frei).
5. **Aufzeichnung immer an:** jede Sitzung wird als asciicast gespeichert (Eingaben und Ausgaben), im Audit-Log mit Beginn, Ende, Benutzer, Host, Quelle; Aufzeichnungen nur mit `audit:read` abspielbar, Aufbewahrung konfigurierbar.
6. **Begrenzungen:** maximale Sitzungsdauer und Leerlauf-Timeout, gleichzeitige Sitzungen pro Host begrenzt, sichtbarer Hinweis „Sitzung wird aufgezeichnet“.

**Umsetzung im Agenten:**

| Agent läuft als | Shell entsteht durch |
|---|---|
| systemd-Dienst | PTY mit konfiguriertem Benutzer (Standard: eigener Wartungsbenutzer, nicht root; `sudo` nach Host-Regeln) |
| Container | kurzlebiger Hilfscontainer mit `--pid=host --privileged`, der per `nsenter -t 1` in die Namensräume des Hosts wechselt und eine Login-Shell des konfigurierten Benutzers startet; wird nach Sitzungsende entfernt |

Das Hilfscontainer-Image ist dasselbe Agent-Image (anderer Befehl), damit keine weiteren Images nötig sind. Der KI-Assistent bekommt **niemals** Zugriff auf das Host-Terminal.

**Umsetzung in M4:**

- Nur die Container-Variante des Agenten. Der Agent bietet `GET /_agent/hostshell` (WebSocket über den Tunnel) nur
  mit `CON10ER_AGENT_HOST_SHELL=true` an und meldet das in `/_agent/info`. Er startet einen Hilfscontainer mit
  `--privileged --pid=host` und `nsenter -t 1 -m -u -i -n -p -- su -l <Benutzer>`, hängt sich mit TTY an und entfernt
  ihn danach (auch bei Abbruch). Benutzer über `CON10ER_AGENT_HOST_SHELL_USER` (Standard `root`, empfohlen ist ein
  eigener Wartungsbenutzer), Image über `CON10ER_AGENT_HOST_SHELL_IMAGE`.
- Der Server-Endpunkt `GET /api/v1/environments/{envId}/host-shell` spricht dasselbe Protokoll wie das
  Container-Terminal und reicht Ein- und Ausgaben zwischen Browser und Agent weiter. Geprüft werden in dieser
  Reihenfolge: `host:shell` für genau diese Umgebung, Anmeldesitzung statt API-Token, Umgebung vom Typ Agent,
  Server-Freischaltung `hostShellEnabled` (nur `settings:manage`, auditiert), zweiter Faktor vorhanden und höchstens
  5 Minuten alt, Agent verbunden und bietet die Funktion an, freier Platz im Limit. Abweisungen werden auditiert.
- Begrenzungen: `CON10ER_HOST_SHELL_MAX_SESSIONS` (2 pro Host), `CON10ER_HOST_SHELL_MAX_DURATION` (60 min),
  `CON10ER_HOST_SHELL_IDLE_TIMEOUT` (15 min ohne Eingabe). Die Zählung gleichzeitiger Sitzungen liegt im Speicher des
  Servers (bei mehreren Server-Instanzen gilt sie pro Instanz).
- Aufzeichnung immer an (asciicast v2 mit `i`-, `o`- und `r`-Ereignissen), unabhängig von
  `CON10ER_TERMINAL_RECORDING`; ohne schreibbare Aufzeichnung startet keine Sitzung. `terminal_sessions.kind`
  unterscheidet `container` und `host`; Audit-Ereignisse `host.shell.start` und `host.shell.end`.

**Abweichungen:** Hilfscontainer-Image ist `alpine:3.22` statt des Agent-Images (das Agent-Image enthält kein
`nsenter`/`su`); die systemd-Variante mit PTY entfällt, weil es bisher nur den Agenten als Container gibt; Bindung an
Host-Tags gibt es noch nicht (Tags fehlen), nur an einzelne Umgebungen. Das **Vier-Augen-Prinzip** ist noch nicht
umgesetzt und folgt mit dem Freigabe-System (M9); ebenso die konfigurierbare Aufbewahrung der Aufzeichnungen und der
Hinweis „Sitzung wird aufgezeichnet“ in der Oberfläche.

**Härtung des Agenten (M4):** Mit `CON10ER_AGENT_DENY_PRIVILEGED=true` prüft der Agent den Rumpf von
`POST /containers/create` und `POST /containers/{id}/exec` und antwortet mit 403 und Begründung bei `Privileged`,
`PidMode`/`IpcMode`/`NetworkMode`/`UsernsMode` = `host`, `CapAdd` `ALL`/`SYS_ADMIN` sowie Bind-Mounts von `/`, des
Docker-Sockets oder von `/run` bzw. `/var/run`. Der eigene Hilfscontainer des Host-Terminals ist davon nicht betroffen,
weil der Agent ihn direkt beim Docker-Daemon anlegt und nicht über den Proxy.

### 4.12 KI-Assistent

Ein Sprachmodell kann CON10ER bedienen – lesend, vorschlagend oder ausführend –, aber **nie mit mehr Rechten als ein Mensch in derselben Rolle** und nie ohne Spur im Audit-Log.

**Anbindung (eine oder mehrere):**

| Weg | Für | Umsetzung |
|---|---|---|
| **MCP-Server** | Claude, Claude Code und andere MCP-fähige Clients | Endpunkt `/mcp` (Streamable HTTP), Anmeldung per OAuth 2.1 oder API-Token des Dienstkontos; Werkzeuge werden aus der OpenAPI-Beschreibung abgeleitet und gezielt freigegeben |
| **Eingebauter Chat** | Bedienung direkt in der Oberfläche | Server spricht mit einem Modellanbieter (Anthropic, OpenAI-kompatible API) oder einem lokalen Modell (Ollama); Schlüssel verschlüsselt gespeichert |
| **REST-API** | eigene Agenten, Automatisierung | normale API mit Token des Dienstkontos; gleiche Freigaberegeln |

**Dienstkonto statt Benutzerrechten:** Jede Anbindung läuft über ein **Dienstkonto** (z. B. `svc-assistant`) mit RBAC-Rolle, Geltungsbereich (Umgebungen/Tags/Stacks), Ablaufdatum und Tageslimit für Aktionen. Im eingebauten Chat gilt zusätzlich: der Assistent darf nie mehr als der Benutzer, der den Chat führt (Schnittmenge beider Rechte).

**Freigaben nach Risiko:** Jedes Werkzeug ist einer Stufe zugeordnet; die Stufen sind pro Anbindung einstellbar.

| Stufe | Beispiele | Standard |
|---|---|---|
| Lesen | Container, Logs, Stacks, Scans, Metriken | automatisch |
| Betrieb | starten, stoppen, neu starten, Backup anlegen | automatisch auf Staging, sonst Freigabe |
| Ändern | Compose bearbeiten, deployen, Images aktualisieren | Freigabe nötig |
| Zerstörend | löschen, Volumes leeren, Restore, Prune | Freigabe durch zwei Personen |
| Gesperrt | Benutzer, Rollen, Einstellungen, Secret-Werte, Host-Terminal, Container-Terminal | nie |

**Arbeitsweise:**

- Der Assistent legt für ändernde Vorhaben einen **Plan** an (Schritte, Risikostufe je Schritt, betroffene Ressourcen, Diff, geschätzte Ausfallzeit). Freigeben lässt sich der ganze Plan, einzelne Schritte oder ein späterer Zeitpunkt (Wartungsfenster).
- Freigaben erscheinen im Chat, in der Benachrichtigungsglocke und über die Benachrichtigungskanäle (4.10); sie laufen nach einer einstellbaren Zeit ab. Niemand kann eine eigene Anfrage freigeben; der Assistent kann nichts freigeben.
- Schutzmechanismen pro Anbindung: automatisches Backup vor Änderungen, automatisches Rollback bei fehlgeschlagenem Healthcheck, Sperre außerhalb von Wartungsfenstern.
- **Not-Aus:** sperrt das Dienstkonto sofort, bricht laufende Pläne ab und widerruft alle Tokens; Entsperren nur durch Administratoren.

**Nachvollziehbarkeit:** Jeder Werkzeugaufruf (auch lesend) steht im Audit-Log mit Akteur `assistant:<konto>`, Anbindung, Sitzung, Plan-ID und – bei Freigaben – wer freigegeben hat. Unterhaltungen des eingebauten Chats werden mit Aufbewahrungsfrist gespeichert.

**Sicherheit gegen Prompt-Injection:** Inhalte, die der Assistent liest (Logs, Dateien, Compose-Dateien, Git-Commits, Scan-Texte), gelten als nicht vertrauenswürdig. Deshalb entscheidet nie das Modell über Rechte: Rechte, Stufen und Freigaben prüft ausschließlich der Server. Secret-Werte werden dem Assistenten nie geliefert (nur Namen), Ausgaben werden auf bekannte Secret-Werte gefiltert.

**Umsetzung in M9:**

- **Freigabe-System** (`approval_requests`, `approval_decisions`, Migration 00014): Eine Anfrage ist ein Plan aus Werkzeug-Schritten. Den Text jedes Schritts (`summary`), die betroffene Umgebung, die geprüften Rechte und – bei Stack-Änderungen – den Diff erzeugt der **Server** aus den Argumenten, nicht der Antragsteller; die Begründung des Antragstellers wird nur als ungeprüfter Text gezeigt. Status: `pending` → `approved` → `executed`/`failed`, oder `rejected`, `expired`, `cancelled`. Regeln: Niemand entscheidet über die eigene Anfrage; Dienstkonten (also auch jeder Assistent) und API-Tokens entscheiden nie (nur Anmeldesitzungen); Entscheidende brauchen `approval:decide` und das Recht jedes Schritts in dessen Umgebung; Vier-Augen heißt zwei verschiedene Personen. Nach der letzten nötigen Freigabe führt der Server den Plan **mit den aktuellen Rechten des Antragstellers** aus (Token noch gültig? Konto aktiv? im Chat ∩ Assistent-Rolle) – jeder Schritt läuft durch denselben Handler wie ein API-Aufruf und wird dort erneut geprüft und auditiert (`actorType` `assistant`, Details mit `approvalId`, `approvedBy`, `connection`). Ein Plan stoppt beim ersten Fehler. Beim Neustart des Servers werden halb ausgeführte Pläne als `failed` markiert. Ereignisse `approval.requested`, `approval.decided`, `approval.executed`, `approval.failed` gehen über die Benachrichtigungen (4.10); die Glocke im Kopf zeigt `GET /approvals/summary`.
- **Stufen:** `read` (sofort), `change` (Standard: eine Freigabe), `critical` (Standard: Vier-Augen); einstellbar global unter Einstellungen → KI-Assistent, ebenso die Ablaufzeit (5–1440 min, Standard 30). „Betrieb“ und „Ändern“ aus der Tabelle oben sind zu `change` zusammengefasst; kritisch ist derzeit `container_remove`.
- **Werkzeuge** (gemeinsam für MCP und Chat, `GET /assistant/tools`): lesend `list_environments`, `get_host_stats`, `list_containers`, `get_container` (Umgebungsvariablen ohne Werte), `get_container_logs`, `list_stacks`, `get_stack` (Compose, Variablennamen, Secret-Namen), `list_images`, `list_scans`, `get_scan`, `list_jobs`, `get_job`, `list_backup_policies`, `get_approval`; ändernd `container_start|stop|restart`, `stack_update_draft` (mit Diff), `stack_deploy` (an die geprüfte Entwurfsversion gebunden), `stack_redeploy`, `image_pull`, `scan_image`, `backup_run`, `job_create`; kritisch `container_remove`. Es gibt bewusst kein Werkzeug für Shell/Exec, Dateien schreiben, Secret-Werte, Benutzer, Rollen oder Einstellungen. Alle Ausgaben werden auf bekannte Secret-Werte gefiltert (Stack-Secrets, Webhook-Secrets, Git-Zugangsdaten, Kanal- und Backup-Geheimnisse, Anbieter-Schlüssel; auch JSON-maskiert und zeilenweise) und auf 48 KiB begrenzt.
- **MCP** (`POST /mcp`): eigene, schlanke Umsetzung von Streamable HTTP (JSON-RPC 2.0; `initialize`, `ping`, `tools/list`, `tools/call`, Notifications; Protokollversionen 2025-03-26, 2025-06-18, 2025-11-25; nur JSON-Antworten, kein SSE, keine Sitzungs-ID). Begründung: vier Methoden, keine neue Abhängigkeit, Anmeldung, Rechte, Rate-Limit und Audit direkt im Server. Anmeldung nur mit API-Tokens von **Dienstkonten** (Bearer), `Origin`-Prüfung gegen DNS-Rebinding, Rate-Limit pro Token (`CON10ER_MCP_RATE_LIMIT`). OAuth 2.1 ist noch nicht umgesetzt.
- **Eingebauter Chat:** Der Server ruft eine Anthropic-kompatible Messages-API auf (Basis-URL, Modell (Pflichtfeld, kein Standardwert), Schlüssel verschlüsselt in `settings`; Verbindungen über netguard, private Ziele nur mit `CON10ER_ASSISTANT_ALLOW_PRIVATE`/`…_ALLOW_HOSTS`). Höchstens 8 Modellaufrufe pro Nachricht; Inhalte werden unverändert gespeichert (`assistant_conversations`, `assistant_messages`), damit Thinking-Blöcke korrekt zurückgespielt werden; Aufbewahrung `CON10ER_ASSISTANT_RETENTION_DAYS`. Rechte: Benutzer ∩ Rolle `assistant`; nur mit Sitzung und `assistant:use`. OpenAI-kompatible APIs und Ollama sind nicht umgesetzt.
- **Not-Aus** (`PUT /assistant/enabled`, `settings:manage`, auditiert): `/mcp` antwortet 503, der Chat ist gesperrt, API-Tokens von Dienstkonten mit Rolle `assistant` werden überall abgewiesen, offene Anfragen von Assistenten (MCP, Chat, Assistent-Konten) werden abgebrochen, laufende Pläne stoppen vor dem nächsten Schritt. Abweichend vom Entwurf oben werden Tokens **nicht widerrufen** (Wiedereinschalten stellt den Betrieb her); Anfragen von Menschen bleiben offen.
- **Rechte:** neu `approval:decide` (umgebungsbezogen), `assistant:use`, `assistant:manage`; Administrator hat alle, Operator `approval:decide` und `assistant:use`, die Rolle `assistant` keines davon. Seit 0.2.0 (Migration 00028) verwaltet die Rolle `assistant` zusätzlich Backups (inkl. Wiederherstellung), Jobs, Git, Registries, Scan-Richtlinien, Benachrichtigungen, Hosts, Einstellungen (HTTPS) und Updates; ausgenommen bleiben Zugriffsverwaltung, Terminal, Dateien und Secret-Werte. Assistent-Konten ändern über REST nichts direkt: außer Lesen sind nur `POST /approvals` und `POST /approvals/{id}/cancel` erlaubt (`assistant_plan_required`), jede Änderung läuft als Plan mit Freigabe.
- **Nicht umgesetzt:** Freigabe einzelner Schritte oder zu späterem Zeitpunkt, Wartungsfenster, automatisches Backup/Rollback vor Änderungen, Tageslimit, Stufen pro Anbindung, Geltungsbereich nach Tags/Stacks, eigenes Recht für zerstörende Freigaben.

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

**Umsetzung in M4:**

- **TOTP** nach RFC 6238 (SHA-1, 6 Stellen, 30 s, ±1 Zeitschritt); das Geheimnis liegt AES-256-GCM-verschlüsselt mit
  `CON10ER_SECRET_KEY` in der Datenbank. Einrichtung in zwei Schritten (Geheimnis + `otpauth://`-URI, dann Bestätigung
  mit einem Code); jeder Zeitschritt ist nur einmal verwendbar. Abschalten mit Passwort oder aktuellem Code.
- **Wiederherstellungscodes:** 10 Stück, einmalig verwendbar, nur als SHA-256-Hash (pro Benutzer gesalzen)
  gespeichert; werden beim ersten zweiten Faktor einmal angezeigt und lassen sich mit frischer 2FA neu erzeugen.
- **Anmeldung:** Ist ein zweiter Faktor eingerichtet, antwortet `POST /auth/login` nach richtigem Passwort mit `202`
  und setzt das Cookie `con10er_pending`; der Zwischenstand liegt 5 Minuten serverseitig (`auth_challenges`, nur der
  Token-Hash). `POST /auth/login/mfa` schließt mit TOTP, Wiederherstellungscode oder WebAuthn ab. Höchstens 5 Versuche
  pro Anmeldung; falsche Codes zählen außerdem zur Kontosperre.
- **WebAuthn** (go-webauthn): mehrere Schlüssel pro Benutzer mit Name, Anlage- und Nutzungszeit; Registrierung
  bevorzugt auffindbare Schlüssel (Passkeys). Passwortlose Anmeldung verlangt Benutzerverifikation und zählt zugleich
  als zweiter Faktor. Zeremonie-Daten liegen 5 Minuten serverseitig. Relying-Party-ID und Origin kommen aus
  `CON10ER_PUBLIC_URL`, sonst aus der Anfrage (`Host`, Schema); IP-Adressen sind als RP-ID nicht zulässig.
- **Step-up:** Sitzungen speichern den Zeitpunkt der letzten 2FA-Bestätigung (`sessions.mfa_at`);
  `POST /auth/mfa/verify` erneuert ihn. Host-Terminal, Wiederherstellungscodes, Löschen von Schlüsseln und – sofern
  schon ein Faktor existiert – das Hinzufügen weiterer Faktoren verlangen eine Bestätigung der letzten 5 Minuten
  (`step_up_required`).
- **2FA-Pflicht** ist eine Eigenschaft der Rolle (`requireMfa`). Ohne eingerichteten Faktor sind nur die Kontoseiten
  nutzbar (`mfa_setup_required`); Administratoren können die Faktoren eines Benutzers zurücksetzen (`resetMfa`, beendet
  dessen Sitzungen).
- **API-Tokens** (`c10t_…`, SHA-256-Hash gespeichert) gehören Benutzern oder Dienstkonten, haben optional Ablaufdatum
  und Berechtigungs-Einschränkung (Schnittmenge mit den Rechten des Besitzers). Dienstkonten sind Benutzer der Art
  `service` ohne Passwort. Kontoendpunkte (Passwort, 2FA, Sitzungen, eigene Tokens) akzeptieren nur Sitzungen.

**Abweichungen:** Die Rotation der Sitzung bei Rechteänderung und ein zusätzliches CSRF-Token stehen noch aus (Schutz
weiterhin über die Origin-Prüfung); OIDC und LDAP kamen mit M10.

**Umsetzung in M10:**

- **Identitätsanbieter** (`identity_providers`) der Arten `oidc` und `ldap`, beliebig viele, mit Reihenfolge und
  Schalter. Client-Secret bzw. Bind-Passwort liegen AES-256-GCM-verschlüsselt (wie Stack-Secrets) und werden nie
  zurückgegeben (`secretSet`). Verwaltung mit `settings:manage`; wer eine Standardrolle oder Gruppenzuordnung setzt,
  braucht deren Berechtigungen selbst (keine Rechteausweitung). Netzziele laufen über dieselbe Netzsperre wie Git und
  Benachrichtigungen (`CON10ER_IDP_ALLOW_PRIVATE`, `CON10ER_IDP_ALLOW_HOSTS`); bei LDAP prüft sie die tatsächlich
  angewählte Adresse.
- **OIDC:** Discovery, Authorization Code + PKCE (S256), Prüfung von ID-Token-Signatur, Issuer, Audience, Ablauf und
  `nonce`. `state`, `nonce` und Verifier liegen 10 Minuten in `auth_challenges` (nur der Hash des `state`), werden beim
  Rückruf zuerst gelöscht (einmalig) und sind an das Cookie `con10er_oidc` (`HttpOnly`, `SameSite=Lax`, Pfad
  `/api/v1/auth/oidc/`) gebunden. Fehler führen zurück auf `/login?error=<code>` (`idp_unavailable`, `idp_failed`,
  `state_invalid`, `not_linked`, `username_taken`, `group_denied`, `account_disabled`, `account_locked`,
  `rate_limited`). Das Ziel nach der Anmeldung (`next`) muss ein lokaler Pfad sein.
- **LDAP / AD:** `POST /auth/ldap/{id}/login` – Suche (Dienstkonto oder anonym), Bind als Benutzer, Gruppen über Suche
  oder `memberOf`. Ratenbegrenzung und Kontosperre wie bei lokalen Konten; unbekannte Benutzer und falsche Passwörter
  ergeben dieselbe Antwort (`invalid_credentials`), ein nicht erreichbares Verzeichnis `503 idp_unavailable`.
- **Zuordnung:** `user_identities` verbindet Konto, Anbieter und externe ID (OIDC `issuer|subject`, LDAP DN;
  eindeutig je Anbieter). Verknüpft wird nur darüber, nie über E-Mail oder Benutzernamen. Neue Konten (JIT) haben
  `auth_source = external`, kein Passwort und die Standardrolle; ein schon vergebener Benutzername bricht ab
  (`username_taken`). Administratoren können Identitäten von Hand verknüpfen und lösen (`user:manage` +
  `settings:manage`).
- **Gruppen-Sync:** `group_mappings` (Gruppe oder Muster, optional ohne Groß-/Kleinschreibung → Rolle mit
  Geltungsbereich und/oder lokale Gruppe). Bei jeder Anmeldung wird der Soll-Zustand berechnet und gegen die
  Bindungen und Mitgliedschaften mit `source = external:<anbieter>` abgeglichen; Einträge mit `source = local` werden
  nie verändert. Änderungen landen als `groupsync.apply` im Audit-Log.
- **2FA:** Externe Anmeldungen laufen durch dieselbe Stufe wie lokale (`con10er_pending`; nach OIDC Rückkehr auf
  `/login?mfa=1`, `GET /auth/login/pending` liefert die Methoden). Die serverweite Pflicht steht in `settings`
  (`auth.mfa_policy`: `off`, `local`, `all`) und wirkt wie `requireMfa` einer Rolle; Dienstkonten sind ausgenommen.
  Wer die Pflicht einschaltet, muss selbst einen Faktor haben (`own_mfa_missing`).

**Abweichungen:** Kein periodischer LDAP-Sync – Gruppen werden bei jeder Anmeldung abgeglichen. Es gibt keine
Option je Anbieter, den lokalen zweiten Faktor zu überspringen (ein eingerichteter Faktor wird immer abgefragt).
Bei LDAP sind die Antwortzeiten für unbekannte Benutzer und falsche Passwörter nicht angeglichen.

---

## 6. Autorisierung (RBAC)

### Modell

```
Berechtigung  = <ressource>:<aktion>          z. B. container:exec, stack:deploy, backup:restore
Rolle         = Menge von Berechtigungen
Bindung       = (Benutzer | Gruppe | Dienstkonto) × Rolle × Geltungsbereich
Geltungsbereich = global | Umgebung | Umgebungs-Tag | Stack (Name/Muster)
```

- **Deny by default**, Rechte sind additiv.
- Gruppen kommen lokal, aus OIDC-Claims oder LDAP-Gruppen.
- Prüfung zentral im Server (Middleware + Service-Schicht); der Agent führt nur aus, was der Server signiert/autorisiert anfordert.
- Listen werden serverseitig gefiltert (man sieht nur, worauf man Rechte hat).

### Vordefinierte Rollen (editierbar, eigene Rollen möglich)

| Rolle | Kurzbeschreibung |
|---|---|
| **Administrator** | Alles inkl. Benutzer, Rollen, Einstellungen (außer `host:shell`, das immer einzeln gebunden wird) |
| **Operator** | Hosts/Container/Stacks betreiben, Backups, Jobs; keine Benutzerverwaltung |
| **Deployer** | Stacks bearbeiten und deployen im zugewiesenen Bereich; kein Terminal |
| **Betrachter** | Nur lesen, keine Secrets, keine Logs-Downloads |
| **Auditor** | Audit-Log und Scan-Ergebnisse lesen und exportieren, Terminal-Aufzeichnungen abspielen |
| **Assistent** (Vorlage) | Wie Operator, ohne Terminal, Secret-Werte und Git-Verwaltung; gedacht für Dienstkonten von KI-Assistenten |

### Beispielhafte Berechtigungen

`environment:{read,create,update,delete,enroll}` · `container:{read,start,stop,remove,exec,logs}` · `file:{read,write}` (M8) ·
`stack:{read,edit,deploy,delete,secrets.read}` · `image:{read,pull,remove,scan}` · `volume:{read,write,delete}` ·
`network:{read,manage}` · `git:{read,manage}` · `backup:{read,manage,run,restore}` · `schedule:{read,manage}` ·
`audit:{read,export}` · `user:manage` · `role:manage` · `settings:manage` · `token:manage` ·
`host:shell` · `assistant:{use,manage}` · `approval:{decide,decide.destructive}`

**Umsetzung in M4:**

- Rollen (`roles`, `role_permissions`) sind über die API editierbar; die vordefinierten bleiben bestehen, nur
  Administrator ist gegen Änderungen seiner Berechtigungen gesperrt. Die Rolle am Benutzer bleibt als globale
  Bindung erhalten; zusätzliche **Rollenbindungen** (`role_bindings`) verbinden Benutzer oder Gruppen mit einer Rolle,
  global oder für eine Umgebung. Dienstkonten sind Benutzer und werden wie diese gebunden.
- Jede Berechtigung hat einen Geltungsbereich: global (z. B. `user:manage`, wirkt nur in globalen Bindungen), Umgebung
  (wirkt global und pro Umgebung) oder nur Umgebung (`host:shell`; eine globale Bindung einer solchen Rolle wird
  abgelehnt). Listen von Umgebungen werden nach `environment:read` gefiltert.
- Rechteausweitung ist ausgeschlossen: Wer Rollen, Bindungen oder Tokens vergibt, kann nur Berechtigungen vergeben, die
  er selbst hat.

**Abweichungen:** Berechtigungen sind gröber als oben skizziert und folgen den vorhandenen Funktionen
(`container:{read,logs,start,stop,restart,kill,pause,remove,exec}`, `stack:{read,write,deploy,secrets.read}`,
`image:{read,manage}`, `network:{read,manage}`, `volume:{read,manage}`, `environment:{read,manage}`, `audit:{read,reveal}`,
`user:manage`, `role:manage`, `token:manage`, `settings:manage`, `host:shell`). Geltungsbereiche „Umgebungs-Tag“ und
„Stack“ fehlen noch; Gruppen sind lokal (OIDC/LDAP-Gruppen folgen in M10). Die Gruppentabelle heißt `user_groups`.

**Umsetzung in M10:** Gruppen aus OIDC-Claims und LDAP werden nicht als eigene Gruppen gespeichert, sondern über
Gruppenzuordnungen in Rollenbindungen und Mitgliedschaften lokaler Gruppen übersetzt. Bindungen und Mitgliedschaften
tragen eine Herkunft (`source`: `local` oder `external:<anbieter>`); synchronisierte Einträge zeigt die Oberfläche mit
„aus IdP“.

---

## 7. Agent-Protokoll

1. Agent → Server: `wss://server/agent/connect` mit Client-Zertifikat (mTLS).
2. Über die WebSocket-Verbindung läuft **yamux**; jeder Vorgang ist ein eigener Stream.
3. Server öffnet Streams für Anfragen: `docker.request` (gefilterte Docker-API-Weiterleitung), `compose.run`,
   `exec.attach`, `logs.follow`, `files.*`, `restic.*`, `scan.run`, `stats.subscribe`, `host.shell` (nur wenn lokal freigeschaltet).
4. **Allowlist im Agenten:** Nur bekannte Operationen. Eine Shell auf dem Host gibt es nur über `host.shell`, und nur wenn der Host-Betreiber sie in der Agent-Konfiguration ausdrücklich erlaubt (siehe 4.11); der Agent meldet beim Verbinden, ob sie verfügbar ist.
5. Heartbeat (15 s), automatischer Reconnect mit Backoff, Puffern von Events während kurzer Ausfälle.
6. Versionierung: Agent meldet Protokollversion; Server lehnt inkompatible Agenten mit klarer Meldung ab.

**Umsetzung in M2:**

- Pfade: `POST /agent/v1/enroll` (Token + CSR → Zertifikat, CA) und `GET /agent/v1/connect` (WebSocket).
- Die WebSocket-Verbindung kann von einem Reverse-Proxy terminiert werden. Darin läuft ein eigener **TLS-1.3-Handshake
  mit gegenseitiger Prüfung** gegen die interne CA, erst darüber yamux. Damit bleibt die Agent-Authentifizierung
  Ende-zu-Ende, auch wenn der Proxy das äußere TLS beendet.
- Statt eigener Stream-Typen spricht der Server über jeden Stream schlicht HTTP/1.1: Der Agent ist ein
  **Docker-API-Reverse-Proxy mit Allowlist** (Methode + Pfad, API-Versionspräfix entfernt, `..` verboten) und bietet
  zusätzlich `/_agent/info` und `/_agent/stats`. So nutzt der Server für entfernte Hosts denselben offiziellen
  Docker-Client wie lokal; Logs, Exec (HTTP-Upgrade) und Stats funktionieren ohne Sonderwege.
- In die Gegenrichtung öffnet der Agent Streams zum Server, derzeit für die **Zertifikatserneuerung** (30 Tage vor
  Ablauf; Agent-Zertifikate gelten 90 Tage, das Server-Zertifikat 30 Tage und wird automatisch neu ausgestellt).
- Der Server akzeptiert nur das **zuletzt ausgestellte Zertifikat** einer Umgebung (Seriennummer in der Datenbank).
  Neu-Registrierung oder Löschen des Hosts widerruft damit alte Zertifikate sofort.
- Die Registrierung prüft optional den CA-Fingerabdruck (`CON10ER_CA_FINGERPRINT`); der Befehl aus der Oberfläche
  enthält ihn immer.

---

## 8. Datenmodell (Kern)

| Tabelle | Inhalt |
|---|---|
| `users`, `user_credentials` | Konto, Passwort-Hash, TOTP-Secret (verschl.), WebAuthn-Credentials |
| `groups`, `group_members` | Lokale und synchronisierte Gruppen |
| `roles`, `role_permissions`, `role_bindings` | RBAC inkl. Geltungsbereich |
| `sessions`, `api_tokens` | Sitzungen, Tokens (gehasht) |
| `identity_providers`, `user_identities`, `group_mappings` | OIDC-/LDAP-Konfiguration (Secret verschlüsselt), verknüpfte externe Konten, Gruppenzuordnung (M10) |
| `environments`, `agent_certs` | Hosts, Agent-Zertifikate, Labels |
| `stacks`, `stack_revisions`, `stack_variables` | Stack-Definition, Versionen, Variablen/Secrets |
| `git_credentials`, `stack_git` | Git-Zugangsdaten, Git-Quelle und Webhook-Secret pro Stack (M5; ursprünglich `git_repositories`, `webhooks`) |
| `deployments` | Deploy-Läufe mit Status, Log, Revision |
| `backup_repositories`, `backup_policies`, `backup_snapshots` | restic-Ziele, Richtlinien, Snapshot-Cache (Läufe sind Jobs) |
| `scan_runs`, `vulnerabilities` | Scans und normalisierte Befunde |
| `image_update_checks` | Letztes Ergebnis der Update-Prüfung je Umgebung und Image (M6) |
| `schedules`, `jobs`, `job_runs` | Zeitpläne, Queue, Historie (ein Eintrag in `job_runs` pro Versuch) |
| `notification_channels`, `notification_rules` | Benachrichtigungen (Zustellergebnis am Kanal statt eigener Tabelle, M6) |
| `service_accounts` | Dienstkonten (u. a. für KI-Assistenten) |
| `assistant_connections`, `assistant_policies`, `assistant_conversations` | Anbindungen (MCP, Chat, API), Stufen-Regeln, Chat-Verläufe |
| `plans`, `plan_steps`, `approval_requests` | Vorhaben, Schritte, Freigaben mit Entscheidung und Ablauf |
| `terminal_sessions` | Container- und Host-Terminal-Sitzungen mit Verweis auf die Aufzeichnung |
| `audit_events` | Append-only mit Hash-Kette, ohne persönliche Daten |
| `audit_personal` | Persönliche Daten der Audit-Einträge (Handelnder, Betroffener) mit Salz; nur löschbar, die Kette enthält den Abdruck |
| `audit_conversion` | Stand der einmaligen Umstellung alter Audit-Einträge |
| `settings` | Schlüssel/Wert, versioniert |

---

## 9. Sicherheit (Querschnitt)

- Secrets: Envelope-Verschlüsselung, Master-Key außerhalb der DB, Schlüsselrotation.
- SSRF-Schutz für alle ausgehenden Verbindungen, die Benutzer konfigurieren (Webhooks, Benachrichtigungen, Git, OIDC-Discovery): private Netze nur per Opt-in.
- Strikte CSP, `X-Frame-Options: DENY`, keine Inline-Skripte; HSTS bei HTTPS.
- Rate-Limits: Login, Webhooks, API.
- Warnungen bei riskanten Compose-Optionen (`privileged`, Host-Netz, Socket-Mounts, `cap_add: ALL`).
- Abhängigkeits- und Image-Scans in der CI, reproduzierbare Builds, Lockfiles verpflichtend.
- Host-Terminal nur mit lokaler Freischaltung im Agenten, eigener Berechtigung, frischem zweiten Faktor und Pflicht-Aufzeichnung (4.11).
- KI-Assistent: Rechteprüfung ausschließlich im Server, gelesene Inhalte gelten als nicht vertrauenswürdig, keine Secret-Werte an Modelle, Not-Aus (4.12).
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
    image: ghcr.io/callmetechie/con10er:1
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

**Umsetzung in M11:** Images `ghcr.io/callmetechie/con10er` (Server) und `ghcr.io/callmetechie/con10er-agent`
(distroless; der Agent bringt keine CLI-Werkzeuge mit, restic, Grype und Trivy laufen als eigene Container). Der
Release-Workflow (`.github/workflows/release.yml`) signiert Images und Binaries keylos mit cosign, hängt eine
SPDX-SBOM als Attestation an und erzeugt Build-Provenienz. Das Server-Image prüft sich per
`con10er-server -healthcheck`. Migrationen laufen beim Start automatisch; ein Schema, das neuer ist als das Programm,
verhindert den Start. Threat-Model und Betriebsdokumentation: `docs/threat-model.md`, `docs/installation.md` und die
dort verlinkten Seiten. Noch offen gegenüber diesem Abschnitt: Selbst-Update (10.1), Port 8443/TLS im Server,
Sicherung der eigenen Datenbank als eingebaute Backup-Quelle.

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
│   ├── approvals/              # Pläne, Freigaben, Risikostufen
│   ├── assistant/  mcp/        # KI-Anbindung, MCP-Server
│   ├── terminal/               # Container-/Host-Terminal, Aufzeichnung
│   ├── store/                  # SQL-Zugriff, Migrationen (sqlite/, postgres/)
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
| **M3** | Stacks | Stack-Editor (YAML, Prüfung, Entwürfe), Deploy-Vorschau mit Plan, Historie, Rollback, Variablen/Secrets, Images/Netzwerke/Volumes-Listen | Stacks betreiben |
| **M4** | Zugriffskontrolle | RBAC komplett, Gruppen, Dienstkonten, API-Tokens, TOTP, WebAuthn, **Host-Terminal** (braucht `host:shell` und erneute 2FA) | Teamfähig |
| **M5** | Git | Git-Quellen, Webhooks, Polling, Auto-Deploy/Freigabe, Editor-Änderungen als Commit/PR zurückschreiben | GitOps-light |
| **M6** | Jobs & Scans | Job-Runner, Zeitpläne, Grype/Trivy, Image-Update-Prüfung, Benachrichtigungen | Automatisierung |
| **M7** | Backups | restic-Ziele, Richtlinien, Hooks, Restore | Datensicherung |
| **M8** | Dateien | Container- und Volume-Browser | Komfort |
| **M9** | KI-Assistent | Freigabe-System (Pläne, Stufen, Vier-Augen), MCP-Server, eingebauter Chat, Not-Aus | KI-gestützter Betrieb |
| **M10** | Enterprise-Login | OIDC, LDAP/AD, Gruppen-Sync, 2FA-Pflicht | Firmen-Einsatz |
| **M11** | Release 1.0 | Härtung, Threat-Model, Doku, Upgrade-Pfad, signierte Images | Produktiv |

Das Audit-Log wird ab M1 mitgeschrieben, damit spätere Module keine Lücken haben.
Bis zum vollständigen RBAC (M4) hat jeder Benutzer genau eine der vordefinierten Rollen Administrator, Operator, Betrachter oder Auditor mit globalem Geltungsbereich; seit M4 wirkt diese Rolle als globale Bindung, weitere Bindungen kommen hinzu.
Ein lesender MCP-Server (nur Stufe „Lesen“) kann als Vorabversion schon nach M4 kommen, weil er nur Dienstkonten und Tokens braucht.

### 12.1 Version 0.2.0

Version 0.1.0 enthält M1 bis M11. Für 0.2.0 sind diese Meilensteine geplant; die Reihenfolge ergibt sich aus den
Abhängigkeiten (Laufzeit-Abstraktion vor Swarm und Kubernetes).

| # | Meilenstein | Inhalt |
|---|---|---|
| **M12** | Eigene Datenbank sichern | SQLite (Online-Backup) und PostgreSQL (`pg_dump`) als eingebaute Backup-Quelle mit Richtlinie, Aufbewahrung und Wiederherstellungs-Anleitung |
| **M13** | Assistent-Ausbau | Freigabe einzelner Schritte, Ausführung zu einem späteren Zeitpunkt (Wartungsfenster), Tageslimit für Aktionen, automatisches Backup vor ändernden Schritten |
| **M14** | Host-Labels | Labels und Standort pro Host, Filter in Listen und Seitenleiste |
| **M15** | Backup-Ausbau | SFTP-Ziele (SSH-Schlüssel, `known_hosts`), Bind-Mounts von Stacks, Belegung des Ziels für das Dashboard |
| **M16** | Stack-Editor | Grafische Ansicht bearbeitbar; Änderungen als Commit oder Pull/Merge Request ins Git-Repository zurückschreiben |
| **M17** | Scan-Richtlinien | Deploy warnen oder blockieren bei kritischen Lücken mit Fix, Ausnahmen mit Begründung und Ablaufdatum, Zugangsdaten für private Registries |
| **M18** | TLS im Server | HTTPS direkt im Server (Port 8443) mit eigenem Zertifikat oder ACME, Weiterleitung von HTTP |
| **M19** | Selbst-Update | Prüfung auf neue Releases, Signaturprüfung, Update des Servers (Container und Binary) und der Agenten aus der Oberfläche |
| **M20** | Laufzeiten | Docker-TCP mit TLS ohne Agent, Podman (lokal, über Agent und TCP); gemeinsame Laufzeit-Abstraktion |
| **M21** | Swarm | Swarm-Umgebungen: Nodes, Services, Stacks (`docker stack deploy`), Logs, Skalieren |
| **M22** | Kubernetes | Cluster per Kubeconfig oder Dienstkonto: Namespaces, Workloads, Pods, Logs, Terminal, Manifeste anwenden mit Diff |
| **M23** | Handbuch | Integriertes Handbuch (Kapitel, Suche, Hilfe an Ort und Stelle), aus `docs/` gebaut und in den Server eingebettet; Werkzeuge `handbook.search` und `handbook.read` für Assistent und MCP |
| **M24** | Werkzeug-Abdeckung | Der Assistent (Chat und MCP) verwaltet alles, was die API kann, mit denselben Freigaben, Limits und Audit: Werkzeuge aus der OpenAPI-Beschreibung, Inventar mit Test (`docs/assistent-werkzeuge.md`), Schritte für Menschen („DU“: Host-Schlüssel bestätigen, Secret eintragen, Agent einrichten) mit Pause im Plan, versiegelte Secrets in Plänen |

Swarm und Kubernetes starten in 0.2.0 mit diesen Grundfunktionen; Backups, Dateien und Scans bleiben dort vorerst
Docker- und Podman-Umgebungen vorbehalten.

#### M24: Werkzeug-Abdeckung

Jede Operation der REST-API ist entweder ein Werkzeug des Assistenten oder mit Grund ausgeschlossen
(`docs/assistent-werkzeuge.md`, erzeugt und geprüft von `TestToolInventory`). Die meisten Werkzeuge sind dünne Hüllen
um eine Operation: Ihr Eingabeschema kommt aus `api/openapi.yaml` (über `internal/api/ops.gen.json`), ausgeführt
werden sie im Server über dieselben Handler wie die API, mit dem Principal des Aufrufers – Rechte, Schutzregeln,
Validierung und Audit sind also die der API. Lesende Werkzeuge laufen sofort, ändernde werden Schritte eines Plans mit
Risiko (niedrig, mittel, hoch, kritisch) und durchlaufen Freigabe, Wartungsfenster, Tageslimit und Backup vor
Änderungen wie bisher.

Ausgeschlossen bleiben Anmeldung, Sitzungen und MFA, Tokens (auch für sich selbst), Dienstkonten, Rollen-Definitionen,
Identitätsanbieter, der Not-Aus und die Regeln des Assistenten, Freigeben selbst, Datei- und Terminalzugriff sowie
alles, was ein Secret an das Modell geben würde. Benutzer, Gruppen und Rollen-Zuweisungen sind kritisch und nie für
das eigene Konto oder eine eigene Gruppe möglich.

Schritte für Menschen (`human_step`, im Plan „DU“, Risiko `human`): `manual` (Anweisung mit Link in die Oberfläche),
`host_key` (Host-Schlüssel abrufen, Fingerprint vergleichen und bestätigen) und `secret` (Wert eintragen, versiegelt
im Plan, nur für den Schritt, der ihn per `$step:N` nutzt). Erreicht die Ausführung einen solchen Schritt, hält der
Plan an (Status `waiting`), bis die Person ihn erledigt (`POST /approvals/{id}/steps/{n}/complete`, nur Menschen mit
Sitzung: wer beantragt hat oder entscheiden dürfte) oder CON10ER ihn als erledigt erkennt (Agent verbunden, Secret
vorhanden, Host-Schlüssel gesetzt). Freigegeben wird wie bisher ein Anfang des Plans; DU-Schritte zählen nicht gegen
das Tageslimit. Werkzeuge fügen solche Schritte selbst ein (`backup_target_create` für SFTP, `environment_create` für
Agent-Hosts); `$result:N` übernimmt die ID, die ein früherer Schritt anlegt. Secrets in Werkzeug-Argumenten werden
beim Vorschlag versiegelt (AAD `assistant-plan-secret`) und in API und Audit als „[versiegelt]“ gezeigt.

#### M20: Laufzeit-Abstraktion

Jede Umgebung hat zwei voneinander unabhängige Eigenschaften (Spalten `runtime` und `connection` der Tabelle
`environments`, Migration 00024):

| Eigenschaft | Werte | Bedeutung |
|---|---|---|
| `runtime` | `docker`, `podman`, `swarm`*, `kubernetes`* | Plattform hinter der API; bei Docker und Podman aus der Versionsauskunft (`/version`, Komponente „Podman Engine“) erkannt und bei jeder Versionsänderung neu geprüft |
| `connection` | `socket`, `agent`, `tcp-tls`, `kubeconfig`*, `token`* | Weg vom Server zur Umgebung |
| `kind` | `local`, `socket`, `agent`, `tcp` | Wer den Client hält: die eingebaute Umgebung dieses Servers (`CON10ER_DOCKER_HOST`), weitere Sockets auf dieser Maschine, der Agent-Tunnel oder eine direkte TCP-Verbindung |

\* vorbereitet, umgesetzt in M21 (Swarm) und M22 (Kubernetes).

Die eingebaute Umgebung `local` („dieser Server“) bleibt unverändert die erste Umgebung: Sie wird nicht über die
Oberfläche angelegt oder gelöscht, liefert die Host-Statistik dieser Maschine und dient Backups und Datenbank-Dumps als
bevorzugter Helfer-Host. Weitere Sockets (z. B. Podman neben Docker) sind eigene Umgebungen der Art `socket`.

Docker-TCP mit TLS speichert CA, Client-Zertifikat und Schlüssel versiegelt (`secrets.Box`, AAD `environment-tls/<id>`)
in `environments.tls`; die Verbindung wird vor dem Speichern getestet (`POST /environment-connection-tests`).
`docker compose` bekommt einen privaten Unix-Socket, der über denselben TLS-Dialer weiterleitet, so dass der Schlüssel nie
auf die Platte kommt.

Funktionen je Laufzeit und Verbindung (`features` am Environment, Quelle `runtimes.Capabilities`):

| | Container, Logs, Terminal | Stacks | Dateien, Backups | Scans | Host-Statistik | Host-Terminal |
|---|---|---|---|---|---|---|
| Docker/Podman über Socket | ja | ja | ja (Hilfscontainer) | ja | ja (diese Maschine) | nein |
| Docker/Podman über Agent | ja | ja | ja (Hilfscontainer) | ja | ja | ja (optional) |
| Docker/Podman über TCP mit TLS | ja | ja | ja (Hilfscontainer) | ja | nein | nein |
| Swarm (Manager über Agent, Socket oder TCP) | ja (Manager) | `docker stack deploy` | nein | nein | wie die Verbindung | nur Agent |

Podman: unterstützt ab 4.1 (getestet mit 4.9). Stacks laufen mit `docker compose` gegen den Podman-Socket
(`DOCKER_HOST`), Scanner binden den Podman-Socket ein (rootful `/run/podman/podman.sock`). Der Agent nimmt ohne
`CON10ER_DOCKER_HOST` den ersten vorhandenen Socket aus `/var/run/docker.sock`, `/run/podman/podman.sock` und
`$XDG_RUNTIME_DIR/podman/podman.sock` und meldet Laufzeit und Engine-Version in seiner Info.

Erweiterungspunkte für Swarm und Kubernetes (Paket `internal/runtimes`):

1. Konstanten für Laufzeit und Verbindung ergänzen und `Capabilities` um ihre Funktionen erweitern; die Oberfläche
   blendet Seiten über `features` aus und zeigt Laufzeit-Badges über `web/src/lib/runtimes.ts`.
2. Laufzeiten mit Docker-API (Swarm) nutzen den Dialer ihrer Verbindung weiter; die Erkennung in
   `handlers.detectRuntime` setzt dann `swarm` (Info `Swarm.ControlAvailable`) und lässt gesetzte Werte unangetastet.
3. Laufzeiten mit eigener API (Kubernetes) implementieren `runtimes.Prober` für den Verbindungstest, bekommen eine eigene
   Verbindungsart (`kubeconfig`, `token`) in `CreateEnvironmentRequest` und einen eigenen Client neben
   `docker.Registry`.
4. Auf „Host hinzufügen“ schaltet `AVAILABLE_RUNTIMES` in `web/src/lib/runtimes.ts` die Karten frei; das Formular für
   Kubernetes liegt als `KubernetesConnectForm.svelte` bereit.

Einrichtung und Unterschiede für Betreiber: [Laufzeiten](laufzeiten.md).

#### M21: Swarm

- **Laufzeit:** Eine Swarm-Umgebung ist eine Docker-API-Verbindung (Agent, Socket, TCP mit TLS) zu einem Manager-Node mit
  `runtime = swarm`. Gewählt wird sie beim Anlegen (`CreateEnvironmentRequest.runtime = swarm`); der Server prüft
  `Info.Swarm.ControlAvailable` (`runtimes.Probe.SwarmManager`) und lehnt Nicht-Manager ab. Die Laufzeit wechselt nie
  von selbst; `Environment.swarm` liefert Nodes, Manager und ob die Verbindung noch einen Manager erreicht.
- **Funktionen:** `runtimes.FeatureSwarm`; Compose-Stacks, Dateien, Backups und Scans fehlen im Swarm.
- **API:** `/environments/{envId}/swarm` (Info), `/nodes` (Verfügbarkeit), `/services` (anlegen, Aktionen `scale`,
  `image`, `rollback`, `resume`, `restart`, Logs als Text und WebSocket `/logs/stream`), `/stacks/{name}` (PUT =
  `docker stack deploy`, DELETE = `docker stack rm`), `/networks` (Overlay), `/configs`, `/secrets`. Logik ohne Server
  (Update-Status, Task-Namen, Log-Zeilen, CLI) in `internal/swarm`.
- **Stacks:** Die docker-CLI (`CON10ER_DOCKER_CLI`, im Image aus `docker:29.10.2-cli`) übersetzt Compose-Dateien wie auf der
  Kommandozeile; Stacks erkennt CON10ER am Label `com.docker.stack.namespace`. Migration 00027 legt `swarm_stacks` an
  (zuletzt deployte Datei, Revision, wer und wann).
- **Agent:** Die Allowlist enthält Nodes, Services, Tasks, Configs und Secrets, aber kein `swarm init/join/leave/unlock`
  und kein Entfernen von Nodes. Mit `CON10ER_AGENT_DENY_PRIVILEGED` sind Anlegen und Ändern von Services gesperrt.
- **Rechte:** `swarm:read`, `swarm:manage`; Stacks mit `stack:deploy`, Netzwerke mit `network:*`, Logs mit
  `container:logs`. Audit: `swarm.node.availability`, `swarm.service.*`, `swarm.stack.deploy|remove`,
  `swarm.network.create`, `swarm.config.*`, `swarm.secret.*`.
- **Oberfläche:** Die Seitenleiste folgt der Umgebung im Umschalter (`navForRuntime` in `web/src/lib/nav.ts`):
  Docker-Satz (Docker, Podman, TCP, „Alle Umgebungen“), Swarm-Satz (Dashboard, Services, Stacks, Nodes, Hosts,
  Netzwerke, Configs & Secrets) und Kubernetes-Satz (`kubernetesNav`, siehe M22). Ein leerer Satz fiele auf Docker zurück.
  Einträge mit `dockerOnly` (Backups, Schwachstellen) erscheinen außerhalb von Docker gedimmt mit „nur Docker“.

#### M22: Kubernetes

- **Laufzeit:** Kubernetes-Umgebungen haben `kind = kubernetes`, `connection = token|kubeconfig`. Zugangsdaten und
  Reichweite liegen versiegelt (AAD `environment-kube/<id>`) in `environments.tls`, `docker_host` hält die
  API-Server-URL. Angelegt werden sie über `POST /kubernetes-environments` (Test vorher mit
  `POST /kubernetes-connection-tests`).
- **Client:** Paket `internal/kube` nutzt nur den dynamischen Client von client-go und einfache Anfragen (Version,
  Discovery je Gruppe, Logs, exec über WebSocket mit SPDY-Rückfall) und wandelt in die Typen aus `k8s.io/api` um.
- **Rechte:** wie Container (`container:*`), Skalieren und Manifeste `stack:deploy`.
- **Oberfläche:** Kubernetes-Satz der Seitenleiste (`kubernetesNav` in `web/src/lib/nav.ts`): Dashboard, Workloads,
  Pods, Services & Ingress, ConfigMaps & Secrets, Nodes, Hosts; Startseite beim Wechsel ist `/kubernetes/workloads`
  (`RUNTIME_HOME`). Die Zähler kommen aus der Cluster-Übersicht (`kubeNav` in `kubernetes-nav.svelte.ts`).
- **Assistent:** Werkzeuge `k8s_*` (lesen automatisch; Neustart, Skalieren und Manifeste nur mit Freigabe, Manifeste
  mit Dry-Run und Diff im Plan).

### 12.2 Version 0.3.0: Domains & Zertifikate

Ziel: Einem Projekt (Stack) eine Domain zuweisen; CON10ER verteilt sie richtig auf die Dienste des Projekts und
richtet die Weiterleitung ein. Der öffentliche Eingang ist **GateControl** (eigenes Produkt, optional): CON10ER legt
die Routen über die GateControl-API an; auf jedem CON10ER-Host läuft ein schlankes **GateControl-Container-Gateway**,
das die Dienste im Projektnetz per Docker-DNS erreicht – ohne Host-Ports. Fremdprodukte wie Traefik oder ein
Cloudflare Tunnel werden nicht mitgeliefert (Entscheidung Dezember 2026; der zuvor gebaute Traefik-/Tunnel-Weg ist vor
dem Release ersetzt, Vertrag: `docs/gatecontrol-vertrag.md`). Ein eigener eingebauter Proxy in CON10ER folgt in einer späteren Version.

| # | Meilenstein | Inhalt |
|---|---|---|
| **M25** | GateControl-Anbindung | Eine GateControl-Verbindung pro CON10ER-Installation (Integrations-Token, automatische Kopplung); ein GateControl-Server kann mehrere CON10ER-Installationen bedienen, Routen tragen Eigentum `managed_by` + Installations-Kennung; deklarativer Routen-Abgleich; Ziel, Domain, Ports und Ein/Aus gehören CON10ER, Schutz (Login, WAF, Geo, Rate-Limit) gehört GateControl; Konflikte mit manuellen Routen werden angezeigt |
| **M26** | Domains pro Projekt | Domain am Stack; Vorschlag pro Dienst (Hauptdomain, Subdomain, **Pfad**, nur intern, TCP-Port) anhand von Image, Ports und Compose-Angaben; Übernehmen als neue Revision ohne Host-Ports; Schutz über den Routen-Login von GateControl (Schalter, Methode in GateControl) |
| **M27** | Zertifikate | Durch GateControl (Let’s Encrypt, HTTP-01 pro Hostname, auch für TCP-Routen mit „TLS durch GateControl“); kein Wildcard, kein DNS-01; Status und Ablauf in CON10ER sichtbar |
| **M28** | DNS | Wildcard beim eigenen DNS-Anbieter (Prüfung, DynDNS) oder CON10ER als autoritativer DNS-Server für eine delegierte Zone; Einträge zeigen auf die öffentliche IP von GateControl |
| **M29** | Container-Gateway | Schlanke Variante des GateControl Home Gateway aus derselben Codebasis (`GC_PROFILE=container`): kein Host-Netz, kein Docker-Socket, Ziele = `<dienst>.<netz>` + Port, nur in angehängten Netzen (Ausnahme: die CON10ER-Oberfläche über `GC_ALLOW_TARGETS`); Verbindung pro Host wählbar: **Tunnel** (WireGuard, Heimnetz ohne feste IP), **Direkt** (mTLS, VPS mit fester IP) oder **Lokal** (GateControl auf demselben Host); Version von CON10ER festgelegt; Docker und Podman, Gateways für Swarm und Kubernetes folgen |

Lizenz: Für die Anbindung braucht GateControl eine Edition mit API-Tokens, HTTP- und TCP-Routen; ohne GateControl
bleibt der Betrieb hinter einem eigenen Reverse-Proxy möglich (siehe Handbuch). Änderungen an GateControl und am
Gateway werden in deren Repositories umgesetzt (Plan: Schnittstellenvertrag, Spike, dann parallel).

Für jeden Meilenstein gilt:
- **Assistent:** Jede Funktion ist als Werkzeug verfügbar, im eingebauten Chat ebenso wie extern über MCP und die REST-API, mit Plänen, Freigaben und „DU“-Schritten für alles, was nur ein Mensch beim Registrar oder DNS-Anbieter erledigen kann.
- **Dokumentation:** ausführliche Handbuch-Kapitel (Deutsch und Englisch) mit Schritt-für-Schritt-Anleitungen, Anbieter-Beispielen und Fehlersuche.
- **Einrichtung per Assistent-Dialog (Wizard):** Besonders M28 führt live durch die Einrichtung: Weg wählen, Zone wählen, Voraussetzungen prüfen (Port 53, öffentliche IP, Firewall), Einträge beim Anbieter setzen mit Live-Prüfung über öffentliche Resolver, optionaler zweiter Nameserver, Test. Der KI-Assistent kann denselben Ablauf für den Benutzer durchführen.
- **Mockups** vor der Umsetzung; am Ende 1:1-Abgleich.

### 12.3 Version 0.4.0: Eigener Eingang, alle Plattformen, Betrieb und Editionen

Ziel: CON10ER bekommt einen eigenen eingebauten Eingang für alle, die GateControl nicht nutzen, Domains auf allen
Host-Arten (Docker, Podman, Swarm, Kubernetes), Überwachung mit Alarmen, einen App-Katalog, Wildcard-Zertifikate,
Mandanten und Editionen mit Lizenzprüfung über ACTIV.8. Weiterhin gilt: keine mitgelieferten Fremdprodukte,
Mockups vor der Umsetzung, am Ende 1:1-Abgleich, jede Funktion auch für den Assistenten (Chat, MCP, REST), Handbuch
Deutsch und Englisch.

**Status: alle Meilensteine M30–M36 erledigt, veröffentlicht mit Version 0.4.0 (17.12.2026).** Abweichungen vom
Entwurf: GateControl-Gateway für Kubernetes folgt (braucht eine Erweiterung in GateControl), mit GateControl als
Eingang noch keine eigene IP pro Mandant; die Migrationsnummern 00047–00049 sind frei geblieben.

| # | Meilenstein | Inhalt | Status |
|---|---|---|---|
| **M30** | Eigener Proxy („CON10ER Edge“) | Reverse-Proxy **im CON10ER-Server selbst** (eigener Go-Code, Standardbibliothek, ACME über `golang.org/x/crypto/acme`), **kein zusätzlicher Container** und kein Proxy pro Host: CON10ER nimmt auf 80/443 (und den TCP-Ports der Routen) an; zu Diensten auf anderen Hosts geht der Verkehr über die **bestehende Agent-Verbindung** (der Agent erreicht die Container im Projektnetz). Hosts, die nur per Docker-TCP ohne Agent angebunden sind, brauchen für Domains den Agenten. HTTP/HTTPS, Pfade (mit Präfix-Entfernung), TCP (mit und ohne TLS-Terminierung), HTTP→HTTPS, HSTS, Routen-Login (eigene Routen-Benutzer **und** Anmeldung über CON10ER inkl. OIDC/2FA), IP-Freigaben, Rate-Limit, Zugriffslog. Zertifikate per HTTP-01, mit M36 auch DNS-01/Wildcard. Pro Installation wählbar: **Eingang = GateControl, CON10ER Edge oder keiner**; Routenmodell, Vorschläge und Oberfläche bleiben gleich. DNS-Ziel ist die IP des CON10ER-Servers bzw. die IP des Mandanten (M35). | erledigt |
| **M31** | Alle Plattformen | Gateway und Edge für **Swarm** (Container auf dem Manager, `attachable` Overlay-Netze; Hinweis, wenn ein Netz nicht `attachable` ist) und **Kubernetes** (Deployment und Service im Namespace `con10er-system`, Ziele über Cluster-DNS `<dienst>.<namespace>.svc`, NetworkPolicy); **Podman** (rootful und rootless) im Labor getestet und offiziell unterstützt. Domains pro Projekt auch für Kubernetes-Workloads. | erledigt |
| **M32** | Monitoring & Alarme | Verlauf von CPU, RAM, Disk, Netz und Neustarts pro Host und Container (in der eigenen Datenbank, verdichtet: 1 min für 48 h, 15 min für 30 Tage, 1 h für 1 Jahr); Uptime-Checks (HTTP, TCP, TLS-Ablauf) für Domains und eigene Adressen, aus CON10ER heraus und optional von einem zweiten Host; Alarmregeln (Schwelle, Dauer, Ruhezeiten, Eskalation) über die vorhandenen Benachrichtigungskanäle; Statusseite pro Projekt (optional öffentlich über Edge oder GateControl); Werkzeuge für den Assistenten („Warum ist der Host langsam?“). Export im Prometheus-Format als Option, ohne einen Prometheus mitzuliefern. | erledigt |
| **M33** | App-Vorlagen | Katalog fertiger Stacks (eigener, signierter Katalog im Repository, z. B. Nextcloud, Gitea, Vaultwarden, Uptime-Seiten, Datenbanken), dazu eigene Kataloge aus Git; Formular aus den Parametern der Vorlage (Werte, erzeugte Geheimnisse, Volumes, Ressourcen), Installation als normaler Stack mit Revision, Domain-Vorschlag und optional Backup-Richtlinie; Hinweis auf neue Vorlagen-Versionen mit Vorschau der Änderungen. | erledigt |
| **M34** | Editionen & Lizenz (ACTIV.8) | Produkt `con10er` in ACTIV.8 (Schlüssel-Präfix `CNTR`, angelegt 17.12.2026). Lizenzwerte: `max_hosts`, `max_tenants`, `tenant_ips`, `sso`, `four_eyes`, `monitoring_alerts`, `app_catalog_git`, `wildcard_certs`, `custom_branding`, `priority_support`. Pläne: **Community** (kostenlos, 3 Hosts), **Pro** monatlich/jährlich/Lifetime (20 Hosts, alle Pro-Funktionen, 14 Tage Test), **Provider** jährlich (25 Mandanten bzw. unbegrenzt, eigene IP pro Mandant, Branding, Support), **Betreiber (intern)** (nur vergebbar, alles unbegrenzt, bis 10 Installationen). Bindung an die Installations-ID, signierte Lizenz offline prüfbar, Online-Prüfung alle 24 h, 14 Tage Kulanz; danach nur Pro-Funktionen gesperrt, nie Datenverlust oder Stopp von Containern. Preisvorschlag (Mockups, Stripe-Preise legt der Betreiber an): Pro 9,90 €/Monat, 99 €/Jahr, 299 € Lifetime (bis 1.x); Provider 790 €/Jahr (25 Mandanten), 1.990 €/Jahr (unbegrenzt), Provider netto. | erledigt |
| **M35** | Mandanten | Organisationen (Mandanten) auf einer Instanz: eigene Hosts, Stacks, Benutzer, Gruppen, Rollen, Git-Quellen, Backups, Benachrichtigungen, Domains und Audit-Log; Plattform-Administratoren über allen Mandanten; **Hosts verwalten nur Plattform-Admins und weisen sie zu, ein Host gehört genau einem Mandanten**; Bindungen erhalten den Geltungsbereich „Mandant“; `tenant_id` in allen Kerntabellen (bestehende Daten → Mandant „Standard“); **eigene öffentliche IP pro Mandant** (zugekaufte IPv4 und/oder IPv6 aus dem /64 des Servers): CON10ER Edge hört auf allen IPs, Routen eines Mandanten antworten nur auf dessen IP, DNS-Zonen zeigen auf sie, TCP-Ports gelten pro IP; die IPs richtet der Betreiber am Betriebssystem ein, CON10ER prüft und zeigt die Einrichtung an (mit GateControl als Eingang später, braucht Mehr-IP-Unterstützung in GateControl); Kontingente pro Mandant (Hosts, Stacks, Speicher). | erledigt |
| **M36** | Wildcard-Zertifikate | DNS-01 für `*.zone`: bei CON10ER als DNS-Server per RFC 2136 an den eigenen DNS-Server (nur `_acme-challenge`, eigener TSIG-Schlüssel), bei Anbieter-Zonen per CNAME-Delegation `_acme-challenge.<zone>` → CON10ER-Zone (kein Anbieter-Token außerhalb von CON10ER). Für CON10ER Edge direkt, für GateControl über dessen Erweiterung „DNS-01 für Routen-Zonen“ (Vertrag V0.3, Änderung in GateControl). | erledigt |

**Vier-Augen-Freigaben** (gilt ab 0.4.0 für alle Bereiche): standardmäßig überall **aus**; ein Admin schaltet sie gezielt ein (z. B. Host-Terminal, Deploy auf bestimmten Hosts, kritische Assistenten-Pläne); wer freigeben darf, wird im **Benutzerprofil** festgelegt („Darf Vier-Augen-Freigaben erteilen“), nie für den eigenen Antrag.

Reihenfolge (Vorschlag): M34 und M35 zuerst, weil sie das Datenmodell und die Rechte betreffen; danach M30/M31
(Eingang), M36, M32, M33. Kleinere Reste aus 0.3.0: Host-Shell-Platz direkt nach Sitzungsende freigeben,
Websocket-Handler beim Herunterfahren mitzählen.

Entscheidungen zu 0.4.0: Abschnitt 13, Punkte 9–15 (beantwortet 16./17.12.2026).

---

## 13. Offene Entscheidungen

1. **Was genau soll anders sein als bei Dockhand?** (Zielgruppe, Bedienkonzept, Mandantenfähigkeit, Integration in andere Produkte) – beeinflusst Prioritäten der Roadmap.
2. **Lizenz- und Vertriebsmodell:** privat, Open Source (AGPL/Apache) oder kommerziell mit Lizenzprüfung (z. B. Editionen Community/Pro).
3. **Mandantenfähigkeit:** Sollen mehrere Organisationen/Kunden strikt getrennt auf einer Instanz laufen? (Wenn ja: `tenant_id` von Anfang an im Datenmodell.)
4. **Weitere Orchestratoren:** nur Docker/Compose, oder später Swarm/Podman/Kubernetes? (Beeinflusst Abstraktion im Agenten.)
5. **Datenbank-Standard:** SQLite als Default reicht für die meisten Installationen; PostgreSQL für HA (mehrere Server-Instanzen) ab wann?
6. **KI-Assistent:** Welcher Modellanbieter ist im eingebauten Chat voreingestellt, und soll der Chat schon in 1.0 enthalten sein oder zunächst nur der MCP-Server?
7. **Host-Terminal:** Sollen Host-Sitzungen standardmäßig eine Vier-Augen-Freigabe verlangen oder nur auf Wunsch?
8. **Markenrecherche:** Name „CON10ER“ steht fest; vor öffentlichem Auftritt Marken- und Domainprüfung.
9. **Editionen (M34):** entschieden – siehe M34 (Community 3 Hosts, Pro 20 Hosts, Provider mit Mandanten, Betreiber intern). Vier-Augen nur auf Wunsch, Freigebende im Benutzerprofil.
10. **Lizenzbindung (M34):** entschieden – Installations-ID, 14 Tage Kulanz, danach nur Pro-Funktionen gesperrt.
11. **Mandanten (M35):** entschieden – Hosts verwalten Plattform-Admins, ein Host gehört genau einem Mandanten.
12. **CON10ER Edge (M30):** entschieden – im CON10ER-Server, kein Container pro Host, Weiterleitung über den Agenten; eigene IP pro Mandant.
13. **Routen-Login bei Edge (M30):** entschieden – eigene Routen-Benutzer und Anmeldung über CON10ER.
14. **Monitoring-Speicher (M32):** entschieden – vorhandene Datenbank mit Verdichtung.
15. **App-Katalog (M33):** entschieden – 10–15 verbreitete Apps; die Apps nutzen ihre offiziellen Images (bewusst installierte Fremdsoftware, nicht mitgeliefert).
