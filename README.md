<p align="center"><img src="assets/brand/logo-tagline.svg" alt="CON10ER – Container management, simplified." width="520"></p>

# CON10ER

**Container management, simplified.**

CON10ER ist eine selbst gehostete Plattform zur Verwaltung von Docker-Hosts, Containern und Compose-Stacks –
vom Homelab bis zur professionellen Umgebung.

## Funktionsumfang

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

Betrieb:

- [Installation](docs/installation.md) (Einzel-Host, PostgreSQL, weitere Hosts mit Agenten, systemd)
- [Konfigurationsreferenz](docs/konfiguration.md) (alle `CON10ER_*`-Variablen)
- [Reverse-Proxy](docs/reverse-proxy.md) (Caddy, nginx, Traefik)
- [Datensicherung und Wiederherstellung](docs/datensicherung.md) (SQLite und PostgreSQL)
- [Upgrade](docs/upgrade.md)
- [Härtungs-Checkliste](docs/haertung.md)
- [Hosts für CON10ER Cloud vorbereiten](docs/cloud-hosts.md)
- [Threat-Model](docs/threat-model.md)
- [Release-Verifizierung](docs/release-verifizierung.md) (cosign, SBOM, Provenienz)
- [Changelog](CHANGELOG.md)

Entwicklung:

- [Konzept & Architektur](docs/konzept.md)
- [Marke & Designvorgaben](docs/brand.md)

## Status

**Version 0.4** – Vorabversion; bis 1.0 sind inkompatible Änderungen möglich. Signierte Images: `ghcr.io/callmetechie/con10er` und
`ghcr.io/callmetechie/con10er-agent` (`amd64`, `arm64`). Änderungen stehen im [Changelog](CHANGELOG.md).

Umgesetzte Meilensteine (neueste zuerst):

- **Version 0.4 (M30–M36)**: eigener Eingang CON10ER Edge im Server (HTTP/HTTPS/TCP, Let's Encrypt, Routen-Login),
  Domains auf Docker, Podman, Swarm und Kubernetes, Monitoring mit Uptime-Checks, Alarmregeln und Statusseiten,
  signierter App-Katalog, Wildcard-Zertifikate per DNS-01, Mandanten mit eigener IP und Vier-Augen-Freigaben,
  Editionen (Community, Pro, Provider) mit Lizenzprüfung über ACTIV.8 und Installationsskript `install.sh`.
- **Version 0.3 (M25–M29, Domains & Zertifikate)**: optional GateControl als öffentlicher Eingang mit einem
  Container-Gateway pro Host (Tunnel, Direkt oder Lokal), Domains pro Projekt mit Vorschlag pro Dienst (Hauptdomain,
  Subdomain, Pfad, TCP, intern), Zertifikate durch GateControl, DNS als Wildcard beim Anbieter oder mit eingebautem
  autoritativem DNS-Server (geführter Wizard mit Live-Prüfung); alles auch über Assistent, MCP und REST-API.
- **Version 0.2 (M12–M24)**: Sicherung der eigenen Datenbank, SFTP-Backup-Ziele und Bind-Mounts, Assistent mit
  schrittweiser Freigabe, Wartungsfenstern, Tageslimit und „DU“-Schritten, Host-Labels, Scan-Richtlinien und
  Registry-Zugangsdaten, grafischer Stack-Editor mit Rückschreiben nach Git, HTTPS im Server (eigenes Zertifikat oder
  ACME), Selbst-Update mit Signaturprüfung, Docker-TCP, Podman, Docker Swarm und Kubernetes, integriertes Handbuch
  (Deutsch/Englisch) und Assistent-Werkzeuge für fast alle API-Operationen (Chat und MCP).
- **M11 (Release-Vorbereitung)**: Härtung (HSTS, Größenlimits für Anfragen, Ratenbegrenzung für Step-up, Passwortänderung und
  Agent-Registrierung, Healthcheck im Image, Start mit schreibgeschütztem Root-Dateisystem), sicherer Upgrade-Pfad
  (automatische Migrationen, Start-Sperre bei neuerem Schema), Threat-Model, Betriebsdokumentation und signierte
  Releases mit SBOM und Build-Provenienz.
- **M9 (KI-Assistent)**: Freigabe-System (Pläne mit Schritten, Diff, Stufen, Vier-Augen-Prinzip, Ablauf), MCP-Server
  unter `/mcp` für Claude und andere MCP-Clients, eingebauter Chat mit einer Anthropic-kompatiblen API und Not-Aus;
  Oberflächen „Freigaben“, „KI-Assistent“ und Einstellungen → KI-Assistent.
- **M10 (Enterprise-Login)**: Anmeldung über OpenID Connect (mehrere Anbieter, Authorization Code mit PKCE) und
  LDAP / Active Directory, Anlage von Konten bei der ersten Anmeldung, Gruppenzuordnung auf Rollen und lokale Gruppen
  bei jeder Anmeldung sowie eine serverweite 2FA-Pflicht.
- **M7 (Backups)**: Sicherung von Volumes und Stacks mit restic auf lokale Verzeichnisse, S3, Backblaze B2 oder
  restic-REST-Server; Richtlinien mit Hooks (Befehle, Container stoppen/starten) und Aufbewahrung, Snapshots
  durchsuchen und wiederherstellen (in ein neues Volume oder – mit Bestätigung – in das ursprüngliche).
- **M8 (Dateien)**: Datei-Browser für Container und Volumes (Navigieren, Editor, Upload, Download als tar.gz, Ordner
  anlegen, Umbenennen und Löschen in Volumes).
- **M6 (Jobs & Scans)**: persistente Job-Warteschlange mit Wiederholungen, Zeitplänen (Cron mit Zeitzone und Jitter),
  Schwachstellen-Scans mit Grype oder Trivy, Prüfung auf Image-Updates, Auto-Update von Stacks, geplantes Aufräumen
  und Befehle in Containern sowie Benachrichtigungen (Webhook, ntfy, Gotify, Slack, Discord, Teams, Matrix, E-Mail)
  mit Regeln.
- **M5 (Git)**: Stacks aus Git-Repositories (HTTPS-Token oder SSH-Deploy-Key), manueller Abgleich mit Schutz lokaler
  Änderungen, „Abgleichen und deployen“, Webhooks (GitHub, GitLab, Gitea/Forgejo, generisch mit HMAC), Polling und
  Auto-Deploy.
- **M4 (Zugriffskontrolle)**: RBAC mit eigenen Rollen, Gruppen und Rollenbindungen pro Umgebung, Dienstkonten und
  API-Tokens, zweiter Faktor mit TOTP und WebAuthn/Passkeys (auch passwortlos), 2FA-Pflicht pro Rolle, abgesichertes
  **Host-Terminal** und optionale Härtung des Agenten gegen privilegierte Container.
- **M3 (Stacks)**: Compose-Stacks mit Entwurf, Prüfung, Deploy-Vorschau, Revisionen, Rollback und verschlüsselten
  Secrets; Listen für Images, Netzwerke und Volumes.
- **M2 (Mehrere Hosts)**: entfernte Docker-Hosts über `con10er-agent`, Host- und Container-Statistiken sowie ein
  Web-Terminal in Containern mit Aufzeichnung.
- **M1**: Benutzer, Rollen, Audit-Log mit Hash-Kette, lokaler Docker-Host, Container-Aktionen, Live-Logs.

Roadmap und Hintergründe siehe [Konzept](docs/konzept.md#12-roadmap-meilensteine).

### Schnellstart

```bash
DOCKER_GID=$(stat -c %g /var/run/docker.sock) docker compose -f deploy/docker-compose.yml up -d
docker logs con10er 2>&1 | grep setup_token
```

Danach `http://localhost:8080` öffnen und mit dem Setup-Token den ersten Administrator anlegen. Für den produktiven
Betrieb (HTTPS, PostgreSQL, Agenten, Sicherung) siehe [Installation](docs/installation.md).

### Weiteren Host anbinden

Unter **Hosts → Host hinzufügen** einen Namen vergeben. CON10ER zeigt dann einen `docker run`-Befehl mit einem
Einmal-Token (15 Minuten gültig) und dem Fingerabdruck der internen CA. Diesen Befehl auf dem neuen Host ausführen:
Der Agent baut eine ausgehende Verbindung zum Server auf (WebSocket, darin gegenseitig geprüftes TLS 1.3). Auf dem
Host muss kein Port geöffnet werden. Der Server muss für den Agenten unter `CON10ER_PUBLIC_URL` erreichbar sein.
Der Agent reicht nur freigegebene Teile der Docker-API durch; Swarm, Plugins, Secrets und Configs sind gesperrt.
Mit `CON10ER_AGENT_DENY_PRIVILEGED=true` weist er zusätzlich Container ab, die den Host übernehmen könnten
(privilegiert, PID-/IPC-/Netzwerk-/User-Namespace des Hosts, `CapAdd` `ALL`/`SYS_ADMIN`, Einbinden von `/` oder des
Docker-Sockets, privilegierte Exec-Sitzungen) und antwortet mit 403 und einer Begründung.

### Zugriffskontrolle

- **Rollen** sind Mengen von Berechtigungen (`GET /api/v1/permissions`); die vordefinierten Rollen lassen sich
  ergänzen, eigene Rollen anlegen. **Rollenbindungen** verbinden Benutzer oder Gruppen mit einer Rolle, global oder für
  eine Umgebung. Die Rolle am Benutzer wirkt wie eine globale Bindung.
- **Dienstkonten** melden sich nur mit **API-Tokens** an (`Authorization: Bearer c10t_…`). Tokens haben ein optionales
  Ablaufdatum und können auf einzelne Berechtigungen beschränkt werden; gespeichert wird nur ein Hash.
- **Zweiter Faktor:** TOTP (Authenticator-App) und WebAuthn (Sicherheitsschlüssel, Passkeys; mehrere pro Benutzer),
  dazu 10 Wiederherstellungscodes. Passkeys funktionieren auch ohne Passwort. Rollen mit „2FA erforderlich“ sperren
  alles außer den Kontoseiten, bis ein zweiter Faktor eingerichtet ist (`mfa_setup_required`).
- **WebAuthn** braucht einen Hostnamen (keine IP-Adresse). Die Relying-Party-ID ist der Hostname aus
  `CON10ER_PUBLIC_URL`, die erlaubte Origin dessen Schema + Host + Port. Ohne `CON10ER_PUBLIC_URL` werden beide aus der
  Anfrage abgeleitet (`Host`-Header, HTTPS über TLS oder `X-Forwarded-Proto` vertrauenswürdiger Proxys). Registrierte
  Schlüssel gelten nur für diesen Hostnamen – bei einem späteren Wechsel müssen sie neu registriert werden.

### Host-Terminal

Eine Shell direkt auf einem entfernten Docker-Host. Sie ist standardmäßig aus und braucht **alles** davon:

1. Der Agent wurde mit `CON10ER_AGENT_HOST_SHELL=true` gestartet (der Server kann das nicht aus der Ferne einschalten).
2. Ein Administrator (`settings:manage`) schaltet sie für die Umgebung ein (`PATCH /api/v1/environments/{envId}` mit `{"hostShellEnabled":true}`;
   wird im Audit-Log vermerkt). Die lokale Umgebung hat kein Host-Terminal.
3. Der Benutzer hat `host:shell` über eine Rollenbindung **für diese Umgebung** (keine vordefinierte Rolle enthält es,
   auch nicht Administrator; globale Bindungen wirken dafür nicht).
4. Der zweite Faktor wurde in den letzten 5 Minuten bestätigt (Anmeldung oder `POST /api/v1/auth/mfa/verify`).
   Benutzer ohne zweiten Faktor werden abgewiesen; API-Tokens ebenfalls.

Der Agent startet dafür einen kurzlebigen Hilfscontainer (`--privileged --pid=host`, Image
`CON10ER_AGENT_HOST_SHELL_IMAGE`), der mit `nsenter -t 1 -m -u -i -n -p -- su -l <Benutzer>` eine Login-Shell auf dem
Host öffnet, und entfernt ihn nach der Sitzung. **Empfehlung:** statt `root` einen eigenen Wartungsbenutzer anlegen
(z. B. `useradd -m -s /bin/bash con10er-ops`, Rechte über `sudo`-Regeln des Hosts) und
`CON10ER_AGENT_HOST_SHELL_USER=con10er-ops` setzen. Jede Sitzung wird immer aufgezeichnet – Eingaben und Ausgaben,
unabhängig von `CON10ER_TERMINAL_RECORDING` – und mit Beginn und Ende im Audit-Log vermerkt.

### Stacks aus Git

1. **Zugangsdaten** (nur für private Repositories) unter `POST /api/v1/git-credentials` anlegen: `https` mit Token oder
   Passwort, oder `ssh` mit privatem Schlüssel (ohne Passphrase) bzw. `"generateKey":true` – dann den gelieferten
   `publicKey` beim Git-Host als Deploy-Key (nur lesend) eintragen. Host-Schlüssel lassen sich in `knownHosts`
   festlegen (Zeilen aus `ssh-keyscan`); ohne sie wird jeder Host-Schlüssel akzeptiert. Secrets werden nie
   zurückgegeben. Verwalten erfordert `git:manage` **global**.
2. **Stack verbinden:** `PUT /api/v1/stacks/{stackId}/git` mit `repoUrl` (`https://…`, `ssh://…` oder `git@host:pfad`),
   optional `ref` (Branch oder Tag, leer = Standard-Branch), `composePath` (Standard `compose.yaml`), `envPath`
   (`.env` aus dem Repository; leer = die `.env` des Entwurfs bleibt lokal), `credentialId`, `autoDeploy`,
   `pollIntervalSeconds` (0 = aus, sonst ab 60). Hosts in privaten Netzen werden abgelehnt (`private_host`), außer mit
   `CON10ER_GIT_ALLOW_PRIVATE=true`. Zugangsdaten zuweisen (oder die URL eines Stacks mit Zugangsdaten ändern) braucht
   `git:manage` global, damit niemand mit Rechten nur für eine Umgebung ein Token an einen fremden Host schicken kann.
3. **Abgleichen:** `POST …/git/sync` holt den Stand und schreibt ihn in den Entwurf. Wurde der Entwurf seit dem letzten
   Abgleich im Editor geändert, bleibt er unangetastet (409 `local_changes`, `pendingCommit` zeigt den neuen Stand);
   `{"force":true}` überschreibt, `{"dryRun":true}` liefert nur den Inhalt für einen Vergleich. Beim ersten Abgleich wird
   der Entwurf immer übernommen. `POST …/git/apply` gleicht ab und deployt (Revision mit Kommentar `Git <sha>`).
   Stack-Secrets gelten wie bisher als `${NAME}`.
4. **Webhook:** `POST …/git/webhook-secret` erzeugt das Secret (wird nur einmal angezeigt) und nennt die URL
   `<CON10ER_PUBLIC_URL>/hooks/git/<stackId>`. Beim Git-Host als Inhaltstyp JSON eintragen: GitHub/Gitea/Forgejo
   mit dem Secret als Signatur-Schlüssel, GitLab mit dem Secret als „Secret token“. Eigene Skripte signieren mit
   `X-Con10er-Timestamp: <Unix-Sekunden>` und `X-Con10er-Signature: sha256=<HMAC-SHA256(secret, "<timestamp>.<body>")>`.
   Pushes auf andere Branches/Tags werden ignoriert, Zustellungen nur einmal angenommen (Replay-Schutz), Aufrufe pro
   Stack begrenzt. Ein angenommener Push gleicht den Entwurf ab und deployt mit `autoDeploy` sofort, sonst bleibt das
   Deployen eine bewusste Freigabe.
5. **Polling:** Der Server prüft alle 30 Sekunden, welche Stacks fällig sind, fragt nur den Stand des Refs ab
   (ohne Download) und gleicht bei einem neuen Commit ab wie ein Webhook.

Berechtigungen: `git:read` (Git-Quelle sehen, Namen der Zugangsdaten), `git:manage` (verbinden, abgleichen,
Webhook-Secret; global zusätzlich Zugangsdaten). „Abgleichen und deployen“ braucht zusätzlich `stack:deploy`. Operator
und Deployer haben beides, Viewer, Auditor und Assistent nur `git:read`. Alle Änderungen stehen im Audit-Log
(`git.connect`, `git.configure`, `git.disconnect`, `git.sync`, `git.deploy`, `git.credential.*`, `git.webhook.*`;
Webhook-Zustellungen mit Akteur `webhook`, Polling als `system`/`git-poll`).

### Dateien

Der Datei-Browser steckt im Container im Reiter **Dateien** und bei Volumes hinter **Durchsuchen**
(`/volumes/<Umgebung>/<Volume>`). Er arbeitet nur über die Archiv-API von Docker (`GET/PUT/HEAD
/containers/{id}/archive`) und führt nichts im Container aus; deshalb funktioniert er auch bei gestoppten Containern
und über Agenten.

- **Container:** Verzeichnisse ansehen, Dateien lesen, bearbeiten, anlegen, hochladen und herunterladen, Ordner
  anlegen. Löschen und Umbenennen gehen nicht (`409 unsupported`), weil die Archiv-API dafür nichts anbietet.
- **Volumes:** dazu Löschen und Umbenennen. Für Volumes startet CON10ER einen kurzlebigen Hilfscontainer
  (`CON10ER_FILES_HELPER_IMAGE`, Standard `busybox:1.37`, ohne Netz, schreibgeschütztes Root-Dateisystem, Volume unter
  `/v`, beim Lesen nur lesend eingebunden). Fehlt das Image auf dem Host, wird es beim ersten Zugriff geladen
  (`file.helper.pull` im Audit-Log); klappt das nicht, antwortet der Server `503 helper_image_missing`. Übrig gebliebene
  Hilfscontainer (Label `io.con10er.helper=files`, älter als 30 Minuten) räumt der Server beim Start und alle
  10 Minuten auf allen verbundenen Hosts weg.
- **Editor:** Textdateien bis 1 MiB (YAML und JSON mit Syntaxhervorhebung), Speichern mit Strg+S, Rückfrage bei
  ungespeicherten Änderungen. Binärdateien und größere Dateien lassen sich herunterladen. Schreiben über die API bis
  5 MiB pro Datei; größere Dateien hochladen.
- **Download:** Dateien direkt, Verzeichnisse als `.tar.gz` (unterwegs komprimiert). **Upload:** mehrere Dateien per
  Schaltfläche oder Drag & Drop, mit Fortschritt; vorhandene Dateien werden nach Rückfrage ersetzt. Limit pro Upload
  `CON10ER_FILES_MAX_UPLOAD` (Standard 512 MiB); Uploads werden unter `<DATA_DIR>/spool` zwischengespeichert.
- **Schutz:** Pfade werden normalisiert (kein `..` über die Wurzel); geschrieben wird nie über symbolische Links
  (`symlink`), in Volumes auch nicht unterhalb verlinkter Verzeichnisse. Ersetzte Dateien behalten Besitzer und Rechte.
  `CON10ER_FILES_READ_ONLY=true` verbietet serverweit jede Änderung (`403 read_only`).
- **Berechtigungen** (pro Umgebung bindbar): `file:read` (durchsuchen, lesen, herunterladen) und `file:write`
  (schreiben, hochladen, anlegen, umbenennen, löschen). Operator hat beides, Deployer nur `file:read`; Viewer, Auditor
  und Assistent haben keinen Dateizugriff, weil Dateien Secrets enthalten können. Administrator hat alles.
- **Audit-Log:** `file.read` (Datei im Editor geöffnet), `file.download`, `file.write` (Pfad und Größe, nie der
  Inhalt), `file.upload`, `file.mkdir`, `file.rename`, `file.delete`, jeweils mit Ergebnis.
### Jobs und Zeitpläne

Länger laufende Arbeit läuft als **Job** in einer Warteschlange in der Datenbank. Sie übersteht Neustarts: Jobs, die
beim Beenden des Servers liefen, werden beim nächsten Start als fehlgeschlagen markiert (nicht wiederholt).
`CON10ER_JOB_WORKERS` Jobs laufen gleichzeitig (Standard 4); Jobs mit demselben Sperrschlüssel (z. B. derselbe Stack
oder Scans desselben Hosts) laufen nacheinander. Fehler werden mit exponentiell wachsender Pause wiederholt
(Versuche je Typ, `maxAttempts` bis 10); Fehler, die eine Wiederholung nicht behebt (Container fehlt, Exit-Code ≠ 0,
lokale Änderungen im Entwurf, gesperrter privilegierter Container), beenden den Job sofort. Jeder Typ hat ein
Zeitlimit. Wartende Jobs lassen sich abbrechen, laufende bekommen einen Abbruch-Wunsch und enden kurz darauf.

| Typ | Ziel (`target`) | Zusätzliche Berechtigung |
|---|---|---|
| `scan` | `image`, `images` oder `allImages`, optional `scanner` | `scan:run` |
| `image_update_check` | optional `stackId` | `image:read` |
| `system_prune` | `containers`, `images` (+`allImages`), `networks`, `volumes` | je Auswahl `container:remove`, `image:manage`, `network:manage`, `volume:manage` |
| `git_sync` | `stackId`, optional `deploy`, `force`, `pull` | `git:manage`, mit `deploy` auch `stack:deploy` |
| `stack_update` | `stackId`, optional `force` | `stack:deploy` |
| `container_exec` | `container`, `cmd` (Argumentliste, keine Shell), optional `user`, `workdir`, `timeoutSeconds` (1–3600, Standard 300) | `container:exec` |
| `backup` | `policyId` (Richtlinie der Umgebung) | `backup:run` |
| `backup_check` | `repositoryId`, optional `readDataSubset` (`5%`, `1/10`, `500M`) | `backup:run` |
| `backup_prune` | `repositoryId`, optional `policyId` (vorher `forget` nach deren Aufbewahrung) | `backup:run` |
| `backup_restore` | `repositoryId`, `snapshotId`, `sourcePath`, `targetVolume` oder `inPlace`+`confirm`, optional `stopContainers`, `includes` | `backup:restore` |

`stack_update` prüft die Images des Stacks in der Registry und deployt bei Updates die **aktive Revision** mit
frisch geladenen Images (Kommentar „Auto-Update“); der Entwurf bleibt unberührt. `container_exec` speichert die Ausgabe
(Ende bis 4 KiB im Ergebnis, bis 256 KiB im Protokoll des Versuchs); Umgebungsvariablen werden bewusst nicht
unterstützt, damit keine Geheimnisse in der Job-Tabelle landen.

**Zeitpläne** (`/api/v1/schedules`) starten einen Job-Typ nach einem Cron-Ausdruck (5 Felder oder `@daily`, `@hourly`
…) in einer Zeitzone (Standard UTC). `jitterSeconds` verschiebt jeden Zeitplan um einen festen, aus seiner ID
abgeleiteten Versatz, damit nicht alle zur selben Sekunde starten. Die Beschreibung („täglich um 03:00“) kommt auf
Deutsch oder Englisch (`Accept-Language` oder `?lang=en`); `GET /api/v1/cron-preview?cron=…&timezone=…` prüft einen
Ausdruck und nennt die nächsten Termine. War der Server zum Termin aus, läuft ein überfälliger Zeitplan nach dem Start
**einmal** (kein Nachholen jedes verpassten Termins). Läuft der Job des letzten Termins noch, wird der Termin
übersprungen. `POST /api/v1/schedules/{id}/run` startet sofort.

Rechte: `job:read` (Jobs und Zeitpläne sehen), `job:manage` (anlegen, abbrechen, Zeitpläne verwalten) plus die
Berechtigung des Typs (siehe oben) – auch beim Anlegen und Ändern eines Zeitplans. Geplante Läufe stehen im Audit-Log
als `schedule.fire` mit Akteur `system`/`scheduler`; verändernde Jobs (Aufräumen, Git, Auto-Update, Befehle) und
fehlgeschlagene Jobs zusätzlich als `job.finish`. Fertige Jobs werden nach `CON10ER_JOB_RETENTION_DAYS` gelöscht.

### Schwachstellen-Scans

`POST /api/v1/environments/{envId}/scans` mit `{"image":"nginx:1.27"}` scannt ein Image, das auf dem Host vorhanden ist,
mit **Grype** (Standard) oder **Trivy**. Der Scanner läuft als kurzlebiger Container auf demselben Host (mit
Docker-Socket, nur lesend; Datenbank-Cache in einem Volume `con10er-scan-cache-*`), das Image wird nicht übertragen.
Reihenfolge der Scanner-Wahl: Anfrage → Einstellung der Umgebung (`PATCH /api/v1/environments/{envId}` mit
`{"scanner":"trivy"}`) → Wahl des Mandanten (`PUT /api/v1/settings/scanning/tenant`, nur wenn der Betreiber es erlaubt)
→ Standard des Servers (`PUT /api/v1/settings/scanning`, Einstellungen › Server › Schwachstellen-Scans) →
`CON10ER_SCANNER`. Ergebnisse: `GET /api/v1/scans` (Filter Umgebung, Image, Status),
`GET /api/v1/scans/{id}` mit Funden (Filter `severity` als Mindestschwere, `fixable`, Suche `q`, Seiten),
`GET /api/v1/scans/{id}/export?format=md|json|csv|sarif` als Datei (Markdown für Entwickler und KI, JSON, CSV,
SARIF 2.1.0; dieselben Filter, auditiert als `scan.export`),
`GET /api/v1/environments/{envId}/scans/latest` (neuester erfolgreicher Scan je Image). Mit
`{"scanAfterDeploy":true}` an der Umgebung wird nach jedem erfolgreichen Deploy jedes Image des Stacks gescannt.
Läuft der Agent mit `CON10ER_AGENT_DENY_PRIVILEGED=true`, weist er den Scanner-Container ab (Docker-Socket); der Scan
scheitert dann sofort mit einem Hinweis darauf. Scans älter als `CON10ER_SCAN_RETENTION_DAYS` werden täglich gelöscht,
der neueste erfolgreiche Scan jedes Images bleibt. Rechte: `scan:read`, `scan:run` (alle vordefinierten Rollen dürfen
lesen; Operator und Assistent scannen).

### Image-Updates

`POST /api/v1/environments/{envId}/image-updates/check` (optional `{"stackId":…}`, braucht `job:manage`) startet einen
Job, der für jedes von Containern genutzte Image den Digest in der Registry abfragt (nur `HEAD` auf das Manifest, ohne
Download) und mit den `RepoDigests` des lokalen Images vergleicht. Ergebnisse unter
`GET /api/v1/environments/{envId}/image-updates` (`up-to-date`, `update-available`, `pinned`, `unknown` bei lokal
gebauten Images, `error`). Registries in privaten Netzen sind gesperrt, außer mit `CON10ER_REGISTRY_ALLOW_PRIVATE`
oder `CON10ER_REGISTRY_ALLOW_HOSTS`; Registries ohne TLS in `CON10ER_REGISTRY_PLAIN_HTTP`. Für jeden neuen Digest geht
höchstens eine Benachrichtigung `image.update_available` raus.

### Enterprise-Login (OIDC, LDAP/AD)

Einrichtung unter **Einstellungen → Anmeldung** (Recht `settings:manage`) oder über `/api/v1/identity-providers`.

- **OpenID Connect:** Issuer-URL, Client-ID und Client-Secret; beim Anbieter die angezeigte Redirect-URL
  `<CON10ER_PUBLIC_URL>/api/v1/auth/oidc/<id>/callback` eintragen (ohne `CON10ER_PUBLIC_URL` aus der Anfrage
  abgeleitet). Ablauf: Authorization Code mit PKCE (S256); `state`, `nonce` und PKCE-Verifier liegen 10 Minuten
  serverseitig, sind einmal verwendbar und an das Cookie `con10er_oidc` des Browsers gebunden. Benutzername, E-Mail,
  Anzeigename und Gruppen kommen aus Claims (`preferred_username`, `email`, `name`, `groups`; anpassbar, auch
  verschachtelt mit Punkt). Mit `allowedGroups` dürfen sich nur Mitglieder bestimmter Gruppen anmelden.
- **LDAP / Active Directory:** `ldaps://` oder `ldap://` mit StartTLS (Klartext nur mit ausdrücklicher Freigabe),
  Suche mit Dienstkonto (Bind-DN) oder anonym, danach Bind als Benutzer. Gruppen über eine Gruppensuche oder
  `memberOf`; der Knopf „Active-Directory-Vorgaben“ füllt Filter und Attribute für AD. Auf der Anmeldeseite wählt man
  das Verzeichnis unter „Anmelden über“.
- **Konten:** Externe Identitäten werden nur über Anbieter + externe ID (OIDC: Issuer und Subject, LDAP: DN)
  zugeordnet, **nie über die E-Mail-Adresse**. Mit „Konten bei der ersten Anmeldung anlegen“ entsteht ein Konto ohne
  Passwort mit der gewählten Standardrolle; ist der Benutzername schon lokal vergeben, wird die Anmeldung abgelehnt
  (`username_taken`) – Administratoren können die Identität dann unter **Benutzer → Verknüpfte Identitäten** von Hand
  verknüpfen. Ohne automatische Anlage können sich nur verknüpfte Konten anmelden.
- **Gruppenzuordnung:** Pro Anbieter übersetzen Regeln (Gruppenname oder Muster mit `*`/`?`) Gruppen in Rollen
  (global oder für eine Umgebung) und lokale Gruppen. Bei jeder Anmeldung werden die so vergebenen Bindungen und
  Mitgliedschaften abgeglichen; von Hand vergebene bleiben unberührt. In der Oberfläche tragen synchronisierte
  Einträge die Markierung „aus IdP“.
- **2FA:** Ein vorhandener zweiter Faktor wird auch nach OIDC/LDAP abgefragt. Die serverweite **2FA-Pflicht**
  (`off`, `local` = Konten mit Passwort, `all` = alle Personenkonten) gilt zusätzlich zur Pflicht pro Rolle.
- **Netz:** Anbieter in privaten, Loopback- oder Link-Local-Netzen sind gesperrt, außer mit
  `CON10ER_IDP_ALLOW_PRIVATE=true` oder einem Eintrag in `CON10ER_IDP_ALLOW_HOSTS` (gilt für OIDC und LDAP).
- Lokale Konten bleiben immer nutzbar (Notfallzugang, falls ein Anbieter ausfällt). Alle Schritte stehen im Audit-Log
  (`idp.*`, `auth.login` mit `method` `oidc`/`ldap`, `groupsync.apply`).

### Benachrichtigungen

**Kanäle** (`/api/v1/notification-channels`): `webhook`, `ntfy`, `gotify`, `slack`, `discord`, `teams`, `matrix`,
`email`. Geheime Felder (Webhook-URLs mit Token, Passwörter, Tokens) werden verschlüsselt gespeichert und nie
zurückgegeben; `secretFields` zeigt nur, welche gesetzt sind. Beim Ändern bleiben nicht mitgeschickte Secrets erhalten,
`clearSecrets` entfernt sie. `POST …/{id}/test` schickt eine Testnachricht und liefert `{"ok":…, "error":…}`.
**Regeln** (`/api/v1/notification-rules`) verbinden Ereignisse (auch `job.*` oder `*`), optional Umgebungen und eine
Mindestschwere mit einem Kanal. Ereignisse (`GET /api/v1/notification-events`): `job.failed`, `scan.completed`,
`image.update_available`, `stack.deploy.succeeded`, `stack.deploy.failed`, `git.sync.failed`, `agent.connected`,
`agent.disconnected`, `auth.lockout`, `backup.succeeded`, `backup.failed`. Zustellungen laufen im Hintergrund; der letzte Fehler steht am Kanal
(`lastError`, `lastDeliveryAt`). Webhooks mit `secret` tragen `X-Con10er-Timestamp` und
`X-Con10er-Signature: sha256=<HMAC-SHA256(secret, "<timestamp>.<body>")>`. Ziele in privaten Netzen sind gesperrt,
außer mit `CON10ER_NOTIFY_ALLOW_PRIVATE=true` oder einem Eintrag in `CON10ER_NOTIFY_ALLOW_HOSTS`. Rechte:
`notification:read` (Operator), `notification:manage` (Administrator); beides global.

### Backups

Backups laufen mit **restic** als kurzlebiger Container auf dem Host, dessen Daten gesichert werden (lokaler Socket oder
Agent); die Daten gehen direkt vom Host zum Ziel, nicht über den Server. Image: `CON10ER_RESTIC_IMAGE`
(Standard `restic/restic:0.18.1`). Volumes werden schreibgeschützt unter `/data/<volume>` eingebunden, der restic-Cache
liegt im Volume `con10er-restic-cache`. Der Container hat keine Capabilities außer `DAC_READ_SEARCH`/`DAC_OVERRIDE`
(beim Wiederherstellen zusätzlich `CHOWN`, `FOWNER`, `FSETID`), `no-new-privileges` und kein Log; Passwörter und
Schlüssel gehen nur als Umgebungsvariablen hinein, nie als Argumente oder Labels. Bei Abbruch bekommt restic `SIGINT`
(damit es seine Sperre entfernt), nach 30 s `SIGKILL`; der Container wird immer entfernt.

- **Ziele** (`/api/v1/backup-repositories`): `local` (Verzeichnis auf dem Host, Ziel muss an diesen Host gebunden
  sein; Systemverzeichnisse sind gesperrt), `s3`, `b2`, `rest`. Passwort und Schlüssel werden verschlüsselt gespeichert
  und nie zurückgegeben (`secretFields` zeigt, was gesetzt ist; leere Felder behalten den Wert, `clearSecrets`
  löscht). `…/init` legt das Repository an, `…/test` prüft Erreichbarkeit und Passwort, `…/snapshots` liefert den
  Snapshot-Cache (`…/snapshots/refresh` liest neu), `…/snapshots/{id}/ls?path=` durchsucht einen Snapshot,
  `…/stats`, `…/check` und `…/prune` (Jobs).
- **Richtlinien** (`/api/v1/backup-policies`): Host, Ziel, Quellen (Volumes oder verwaltete Stacks – dann alle benannten
  Volumes des Compose-Projekts plus die Compose-Datei der aktiven Revision unter `/stack/<name>/compose.yaml`),
  zusätzliche Tags, Ausschlüsse, Hooks und Aufbewahrung (`keepLast`, `keepHourly` … `keepYearly`, `keepWithin`, optional
  `prune`). `…/run` startet einen `backup`-Job; Zeitpläne nutzen den Job-Typ `backup` mit `{"policyId":…}`.
- **Hooks** laufen in ihrer Reihenfolge: `exec` (Argumentliste ohne Shell im laufenden Container, z. B. `pg_dump`),
  `stop`, `start`. Schlägt ein Vorher-Hook fehl, wird nicht gesichert. Nachher-Hooks laufen **immer**, und Container,
  die ein Vorher-Hook gestoppt hat, werden danach **immer** wieder gestartet – auch bei Fehler oder Abbruch.
- **Tags** jedes Snapshots: `con10er`, `policy:<id>`, `env:<id>`, `volume:<name>` bzw. `stack:<name>`; als Host steht der
  Name der Umgebung. Die Aufbewahrung (`forget`) gilt nur für Snapshots mit dem Tag der Richtlinie.
- **Wiederherstellen** (`POST …/snapshots/{id}/restore`): ein Verzeichnis des Snapshots (`sourcePath`, z. B.
  `/data/<volume>`) in ein **neues Volume** (wird angelegt, bei Fehler wieder entfernt) oder mit `inPlace` und
  `confirm:true` zurück in das ursprüngliche Volume; `stopContainers` stoppt dabei die Container, die es nutzen, und
  startet sie danach wieder. `includes` beschränkt auf Pfade relativ zu `sourcePath`. Jeder Restore steht im Audit-Log.
- **Netz:** S3- und REST-Ziele in privaten, Loopback- oder Link-Local-Netzen sind gesperrt, außer mit
  `CON10ER_BACKUP_ALLOW_PRIVATE=true` oder einem Eintrag in `CON10ER_BACKUP_ALLOW_HOSTS`. Die Prüfung ist **nach bestem
  Bemühen**: Der Server löst den Namen auf, die Verbindung baut aber restic auf dem Docker-Host auf, dessen DNS und Netz
  anders sein können. Namen, die der Server nicht auflösen kann, gelten nur mit einer der beiden Freigaben.
- **Rechte:** `backup:read` (Ziele, Richtlinien, Snapshots), `backup:run` (Sicherung, Prüfung, Aufräumen starten),
  `backup:manage` (Ziele – global – und Richtlinien verwalten; Hooks brauchen zusätzlich `container:exec` bzw.
  `container:stop`/`container:start`), `backup:restore` (wiederherstellen). Operator hat alle vier, Betrachter, Auditor
  und Deployer lesen, der Assistent liest und startet Sicherungen.
- Nicht enthalten: SFTP-Ziele (bräuchten SSH-Schlüssel und `known_hosts` im Container), Bind-Mounts von Stacks und die
  Sicherung der CON10ER-eigenen Datenbank (siehe [Datensicherung](docs/datensicherung.md)).

### KI-Assistent

Ein Sprachmodell kann CON10ER lesen und Änderungen **beantragen**, aber nie selbst ausführen: Ändernde Werkzeuge legen
eine Freigabe-Anfrage an (Bereich „Freigaben“, Glocke oben rechts), die Menschen entscheiden. Erst dann führt der
Server den Plan mit den aktuellen Rechten des Antragstellers aus. Regeln: keine Freigabe der eigenen Anfrage,
Dienstkonten und API-Tokens geben nie frei, Entscheidende brauchen `approval:decide` und die Rechte jedes Schritts,
Vier-Augen heißt zwei verschiedene Personen. Stufen (`change`: eine Freigabe, `critical`: zwei) und Ablaufzeit stehen
unter Einstellungen → KI-Assistent. Shell, Exec, Dateischreiben und Secret-Werte gibt es für den Assistenten nicht;
bekannte Secret-Werte werden in allen Ausgaben durch `[REDACTED]` ersetzt. Jeder Werkzeugaufruf steht im Audit-Log
(Akteur `assistant:<konto>`).

**MCP einrichten** (z. B. Claude Code oder Claude Desktop):

1. Zugriff → Dienstkonten: Konto anlegen, am besten mit der Rolle `assistant`, und ein API-Token erzeugen.
2. Client verbinden – das Token bestimmt, was der Client sehen und beantragen darf:

```bash
claude mcp add --transport http con10er https://con10er.example.com/mcp \
  --header "Authorization: Bearer c10t_…"
```

Clients mit JSON-Konfiguration für Remote-MCP:

```json
{
  "mcpServers": {
    "con10er": {
      "type": "http",
      "url": "https://con10er.example.com/mcp",
      "headers": { "Authorization": "Bearer c10t_…" }
    }
  }
}
```

Nur Tokens von Dienstkonten werden angenommen (persönliche Tokens: 403). **Eingebauter Chat:** unter Einstellungen →
KI-Assistent Basis-URL einer Anthropic-kompatiblen Messages-API (Standard `https://api.anthropic.com`), Modell
(Pflichtfeld, z. B. ein aktuelles Modell des Anbieters) und API-Schlüssel eintragen (verschlüsselt gespeichert, nie zurückgegeben). Im Chat
handelt der Assistent mit den Rechten des Benutzers, beschränkt auf die Rolle `assistant`. **Not-Aus** (Recht
`settings:manage`): sperrt `/mcp`, den Chat und API-Tokens von Assistent-Konten sofort und bricht offene Anfragen des
Assistenten ab. Rechte: `approval:decide`, `assistant:use` (Operator und Administrator), `assistant:manage`
(Administrator).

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
| `make test` | Go-Tests (PostgreSQL-Test nur mit `CON10ER_TEST_POSTGRES_DSN`, Servertests dort mit `CON10ER_TEST_DRIVER=postgres`) |
| `make lint` | `go vet`, golangci-lint, Prettier und svelte-check |
| `make generate` | Go-Server-Code und TypeScript-Typen aus `api/openapi.yaml` erzeugen |
| `make build` | `bin/con10er-server` und `bin/con10er-agent` bauen |
| `make docker` | Container-Image bauen |

### Konfiguration (Umgebungsvariablen)

Die vollständige Referenz mit Formaten und festen Grenzen steht in [docs/konfiguration.md](docs/konfiguration.md).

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
| `CON10ER_PUBLIC_URL` | – | Adresse, unter der Agenten und Browser den Server erreichen (z. B. `https://con10er.example.com`); bestimmt auch die WebAuthn-Relying-Party; ohne Angabe aus der Anfrage abgeleitet |
| `CON10ER_AGENT_IMAGE` | `ghcr.io/callmetechie/con10er-agent:<Serverversion>` | Image im Registrierungsbefehl |
| `CON10ER_SECRET_KEY` | – | Schlüssel (Base64, 32 Byte) für Stack-Secrets und TOTP-Geheimnisse; ohne Angabe wird `<DATA_DIR>/secret.key` erzeugt – **mitsichern!** |
| `CON10ER_COMPOSE_BINARY` | Suche | Pfad zu `docker-compose` (im Image enthalten) |
| `CON10ER_STACKS_HOST_DIR` | `/opt/con10er/stacks` | Relative Pfade in Compose-Dateien zeigen auf dem Ziel-Host auf `<dir>/<stack>` |
| `CON10ER_TERMINAL_RECORDING` | `true` | Container-Terminals als asciicast unter `<DATA_DIR>/recordings` aufzeichnen (Host-Terminals werden immer aufgezeichnet) |
| `CON10ER_HOST_SHELL_MAX_SESSIONS` | `2` | Gleichzeitige Host-Terminals pro Host |
| `CON10ER_HOST_SHELL_MAX_DURATION` | `60m` | Maximale Dauer einer Host-Terminal-Sitzung |
| `CON10ER_HOST_SHELL_IDLE_TIMEOUT` | `15m` | Host-Terminal endet nach dieser Zeit ohne Eingabe |
| `CON10ER_GIT_ALLOW_PRIVATE` | `false` | Git-Repositories auf Hosts in privaten, Loopback- oder Link-Local-Netzen erlauben (z. B. eigenes Gitea im LAN) |
| `CON10ER_GIT_POLLING` | `true` | Git-Polling für Stacks mit `pollIntervalSeconds` > 0 ausführen |
| `CON10ER_FILES_READ_ONLY` | `false` | Datei-Browser nur lesend: Schreiben, Hochladen, Anlegen, Umbenennen und Löschen sind gesperrt |
| `CON10ER_FILES_MAX_UPLOAD` | `512MiB` | Größte Upload-Anfrage des Datei-Browsers (Bytes oder mit `KiB`/`MiB`/`GiB`) |
| `CON10ER_FILES_HELPER_IMAGE` | `busybox:1.37` | Image der Hilfscontainer für Volumes (braucht `rm` und `mv`); wird bei Bedarf geladen |
| `CON10ER_JOBS` | `true` | Job-Runner, Zeitpläne und Aufräumen ausführen (`false`: Jobs lassen sich ansehen, aber nicht starten) |
| `CON10ER_JOB_WORKERS` | `4` | Gleichzeitig laufende Jobs (1–64) |
| `CON10ER_JOB_RETENTION_DAYS` | `30` | Fertige Jobs nach so vielen Tagen löschen (`0` = behalten) |
| `CON10ER_SCANNER` | `grype` | Standard-Scanner: `grype` oder `trivy` (gilt, solange unter Einstellungen › Server › Schwachstellen-Scans nichts gewählt ist) |
| `CON10ER_SCANNER_GRYPE_IMAGE` | `anchore/grype:v0.122.1` | Image des Grype-Scanners (z. B. Spiegel im eigenen Registry) |
| `CON10ER_SCANNER_TRIVY_IMAGE` | `aquasec/trivy:0.77.0` | Image des Trivy-Scanners |
| `CON10ER_SCAN_RETENTION_DAYS` | `90` | Scan-Ergebnisse nach so vielen Tagen löschen; der neueste je Image bleibt (`0` = behalten) |
| `CON10ER_NOTIFY_ALLOW_PRIVATE` | `false` | Benachrichtigungen an Ziele in privaten/Loopback-Netzen erlauben |
| `CON10ER_NOTIFY_ALLOW_HOSTS` | – | Kommagetrennte, immer erlaubte Ziele (Hostnamen, `*.lan`, IPs, CIDRs) |
| `CON10ER_IDP_ALLOW_PRIVATE` | `false` | OIDC-Anbieter und LDAP-Server in privaten, Loopback- oder Link-Local-Netzen erlauben (z. B. Keycloak oder AD im LAN) |
| `CON10ER_IDP_ALLOW_HOSTS` | – | Kommagetrennte, immer erlaubte Identitätsanbieter (Hostnamen, `*.lan`, IPs, CIDRs) |
| `CON10ER_REGISTRY_ALLOW_PRIVATE` | `false` | Update-Prüfung gegen Registries in privaten Netzen erlauben |
| `CON10ER_REGISTRY_ALLOW_HOSTS` | – | Immer erlaubte Registries (wie oben) |
| `CON10ER_REGISTRY_PLAIN_HTTP` | – | Registries (`host[:port]`), die ohne TLS angesprochen werden |
| `CON10ER_RESTIC_IMAGE` | `restic/restic:0.18.1` | Image, mit dem Backups auf den Hosts laufen (z. B. Spiegel im eigenen Registry) |
| `CON10ER_BACKUP_ALLOW_PRIVATE` | `false` | S3- und REST-Backup-Ziele in privaten/Loopback-Netzen erlauben (z. B. MinIO im LAN) |
| `CON10ER_BACKUP_ALLOW_HOSTS` | – | Immer erlaubte Backup-Ziele (Hostnamen, `*.lan`, IPs, CIDRs) |
| `CON10ER_ASSISTANT_ALLOW_PRIVATE` | `false` | Modell-Anbieter des Chats in privaten/Loopback-Netzen erlauben (z. B. eigener Proxy im LAN) |
| `CON10ER_ASSISTANT_ALLOW_HOSTS` | – | Immer erlaubte Modell-Anbieter (Hostnamen, `*.lan`, IPs, CIDRs) |
| `CON10ER_MCP_RATE_LIMIT` | `120` | MCP-Anfragen pro Minute und Token |
| `CON10ER_ASSISTANT_RETENTION_DAYS` | `90` | Chat-Unterhaltungen nach so vielen Tagen ohne Aktivität löschen (`0` = behalten) |

Agent (`con10er-agent`):

| Variable | Standard | Bedeutung |
|---|---|---|
| `CON10ER_SERVER_URL` | – | Adresse des Servers (nach der Registrierung gespeichert) |
| `CON10ER_ENROLL_TOKEN` | – | Einmal-Token, nur für die erste Registrierung |
| `CON10ER_CA_FINGERPRINT` | – | Erwarteter Fingerabdruck der Server-CA (empfohlen) |
| `CON10ER_AGENT_DATA_DIR` | `/var/lib/con10er-agent` | Schlüssel und Zertifikat des Agenten |
| `CON10ER_DOCKER_HOST` | `unix:///var/run/docker.sock` | Lokaler Docker-Daemon |
| `CON10ER_AGENT_HOST_SHELL` | `false` | Host-Terminal anbieten (zusätzlich im Server freizuschalten) |
| `CON10ER_AGENT_HOST_SHELL_IMAGE` | `alpine:3.22` | Image des Hilfscontainers (braucht `nsenter`); wird bei Bedarf geladen |
| `CON10ER_AGENT_HOST_SHELL_USER` | `root` | Benutzer auf dem Host, als der sich das Host-Terminal anmeldet (Empfehlung: eigener Wartungsbenutzer) |
| `CON10ER_AGENT_DENY_PRIVILEGED` | `false` | Privilegierte und hostnahe Container sowie privilegierte Exec-Sitzungen abweisen |

### Endpunkte

- `GET /healthz`: Prozess lebt (`con10er-server -healthcheck` prüft ihn, z. B. als Container-Healthcheck)
- `GET /readyz`: Datenbank erreichbar
- `/api/v1/...`: Anmeldung, Benutzer, Umgebungen, Container, Audit-Log – vollständig beschrieben in [`api/openapi.yaml`](api/openapi.yaml)
- `GET /api/v1/environments/{envId}/containers/{containerId}/logs/stream`: Live-Logs per WebSocket
- `GET /api/v1/environments/{envId}/containers/{containerId}/stats/stream`: Container-Statistiken per WebSocket (JSON, etwa einmal pro Sekunde)
- `GET /api/v1/environments/{envId}/containers/{containerId}/exec`: Terminal per WebSocket (Ausgabe binär; Eingabe als JSON `{"type":"input","data":…}` bzw. `{"type":"resize","cols":…,"rows":…}`)
- `GET /api/v1/environments/{envId}/host-shell`: Host-Terminal per WebSocket, gleiches Protokoll (Voraussetzungen siehe oben; Fehlercodes `host_shell_disabled`, `host_shell_unavailable`, `step_up_required`, `mfa_not_configured`, `too_many_sessions`)
- Anmeldung mit zweitem Faktor: `POST /api/v1/auth/login` antwortet mit `202` und `{"mfaRequired":true,"methods":[…]}`
  sowie einem kurzlebigen Cookie `con10er_pending` (5 Minuten); abgeschlossen wird mit `POST /api/v1/auth/login/mfa`
  (`totp`, `recovery` oder `webauthn` nach `POST /api/v1/auth/login/webauthn/options`). Passwortlos:
  `POST /api/v1/auth/passkey/options` und `POST /api/v1/auth/passkey/login`.
- Konto: `/api/v1/auth/mfa…` (Status, TOTP einrichten/bestätigen/abschalten, Wiederherstellungscodes, Step-up),
  `/api/v1/auth/webauthn/credentials…` (Schlüssel registrieren, umbenennen, löschen), `/api/v1/auth/tokens` (eigene Tokens)
- Verwaltung: `/api/v1/permissions`, `/api/v1/roles`, `/api/v1/groups`, `/api/v1/role-bindings`,
  `/api/v1/service-accounts`, `/api/v1/api-tokens`
- Git: `/api/v1/git-credentials`, `/api/v1/stacks/{stackId}/git` (+ `/sync`, `/apply`, `/webhook-secret`)
- Dateien: `/api/v1/environments/{envId}/containers/{containerId}/files` bzw. `…/volumes/{volumeName}/files`
  (`GET` Liste, `DELETE` löschen, `/stat`, `/content` lesen/schreiben, `/mkdir`, `/rename`); außerhalb der
  OpenAPI-Beschreibung `GET …/files/download?path=` (Datei oder `.tar.gz`) und `POST …/files/upload?path=`
  (`multipart/form-data`, Felder `file`, optional davor `size`)
- Jobs: `/api/v1/job-types`, `/api/v1/jobs` (+ `/{jobId}`, `/{jobId}/cancel`), `/api/v1/schedules` (+ `/{id}`,
  `/{id}/run`), `/api/v1/cron-preview`
- Scans und Updates: `/api/v1/environments/{envId}/scans` (+ `/latest`), `/api/v1/scans` (+ `/{scanId}`),
  `/api/v1/environments/{envId}/image-updates` (+ `/check`)
- KI-Assistent: `POST /mcp` (MCP, Streamable HTTP), `/api/v1/approvals` (+ `/summary`, `/{id}`, `/{id}/approve`,
  `/{id}/reject`, `/{id}/cancel`), `/api/v1/assistant/status`, `/enabled`, `/settings`, `/tools`, `/conversations`
  (+ `/{id}`, `/{id}/messages`)
- Benachrichtigungen: `/api/v1/notification-events`, `/api/v1/notification-channels` (+ `/{id}`, `/{id}/test`),
  `/api/v1/notification-rules` (+ `/{id}`)
- Backups: `/api/v1/backup-repositories` (+ `/{id}`, `/init`, `/test`, `/stats`, `/check`, `/prune`, `/snapshots`,
  `/snapshots/refresh`, `/snapshots/{snapshotId}/ls`, `/snapshots/{snapshotId}/restore`), `/api/v1/backup-policies`
  (+ `/{id}`, `/{id}/run`)
- `POST /hooks/git/{stackId}`: Git-Webhooks (ohne Sitzung, Signaturprüfung; max. 1 MiB; Antworten `202`
  `{"status":"accepted"}` bzw. `{"status":"ignored","reason":"ref|event|ping|deleted"}`, `401`, `404`, `409` Replay,
  `413`, `429`)
- `POST /agent/v1/enroll`, `GET /agent/v1/connect`: Registrierung und Tunnel der Agenten
