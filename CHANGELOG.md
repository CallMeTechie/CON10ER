# Changelog

Alle nennenswerten Änderungen an CON10ER stehen in dieser Datei. Das Format folgt
[Keep a Changelog](https://keepachangelog.com/de/1.1.0/), die Versionen folgen
[Semantic Versioning](https://semver.org/lang/de/).

## [Unreleased]

## [0.3.0] – 2026-12

Dritte Vorabversion: Domains & Zertifikate (M25 bis M29, siehe `docs/konzept.md`, Abschnitt 12.2). Neue Migrationen
00029 bis 00034 laufen beim Start automatisch; vorher ein Backup anlegen.

### Hinzugefügt

- **Domains & Zertifikate (M25, M27):** Eingebauter Reverse-Proxy (Traefik, per Digest gepinnt) pro Host, auch als Swarm-Service; Routen per Hostname/Pfad oder TCP-Port an Dienste von Projekten oder an die CON10ER-Oberfläche, ohne Host-Ports. Basic Auth, IP-Freigaben, HTTPS-Umleitung, HSTS, Sicherheits-Header, Upload-Grenze, Live-Zugriffslog. Let's-Encrypt-Zertifikate per HTTP-01 oder DNS-01 (Cloudflare, Hetzner, INWX, IONOS, deSEC, RFC 2136), Wildcards, Staging, Status und Ablaufwarnungen mit Benachrichtigungen. Neue Seite „Domains“ mit Übersicht, DNS & Zertifikate und Proxy, Rechte `proxy:read`/`proxy:manage`, Werkzeuge für den Assistenten, Handbuch-Kapitel „Domains & Zertifikate“.
- **DNS (M28):** Pro Zone wählbar „Wildcard beim Anbieter“ (Cloudflare, Hetzner, INWX, IONOS, deSEC mit API-Token, Live-Prüfung, „Per API eintragen“, DynDNS) oder „CON10ER als DNS-Server“ mit eingebautem autoritativem DNS-Server (Einträge aus Projekten und manuell, Zonentransfer mit TSIG und NOTIFY, RFC 2136 für DNS-01, kein offener Resolver, Ratenbegrenzung); geführter Assistent „DNS einrichten“ mit Live-Prüfung über öffentliche Resolver; Werkzeuge `dns_*` für Chat, MCP und REST inklusive DU-Schritt beim Registrar; neue Rechte `dns:read` und `dns:manage`; Handbuch-Kapitel „DNS“; `CON10ER_DNS`, `CON10ER_DNS_LISTEN`, `CON10ER_DNS_ACME_NAMESERVER`.
- **Domains und DNS verbunden:** Zonen, für die CON10ER zuständig ist, beantworten die Hostnamen der Proxy-Routen automatisch; Zertifikate per DNS-01 laufen über den eingebauten DNS-Server (RFC 2136) oder das API-Token einer Zone beim Anbieter; „DNS & Zertifikate“ zeigt Zonen, ACME und Zertifikate, die Übersicht den DNS-Stand je Hostname.
- **Tunnel für Hosts ohne öffentliche IPv4 (M29):** Heimserver hinter DS-Lite oder CGNAT werden über einen verwalteten Cloudflare Tunnel erreichbar – cloudflared läuft pro Host neben dem Proxy (Image per Digest festgelegt) und leitet an einen eigenen, nicht veröffentlichten Tunnel-Eingang des Proxys. Einrichtung wahlweise mit Tunnel-Token aus dem Cloudflare-Dashboard oder automatisch per API-Token (Tunnel, öffentliche Hostnamen und CNAMEs werden angelegt und mit den Routen nachgezogen); Tokens verschlüsselt. Tunnel-Karte auf Domains → Proxy und geführte Einrichtung mit Live-Status. Hinter dem Tunnel endet TLS bei Cloudflare („TLS bei Cloudflare“), DNS-01 bleibt. Werkzeuge für Assistent, MCP und REST-API; Handbuch-Kapitel „Ohne öffentliche IPv4: Tunnel“.
- **Domains pro Projekt (M26):** Einem Stack eine Domain geben – CON10ER schlägt pro Dienst vor, ob er die Hauptdomain, eine Subdomain, einen Pfad, einen TCP-Port bekommt oder nur intern bleibt (mit Begründung aus Image, Ports und compose.yaml), legt die Routen im Proxy an, entfernt nicht mehr nötige Host-Ports in einer neuen Revision, prüft die DNS-Einträge live und holt die Zertifikate. Tab „Domains“ im Stack, „Domain zuweisen“, Domain-Spalte in der Stackliste, DNS-Status in der Übersicht, REST-API `/stacks/{id}/domains` und Werkzeuge `domains_propose`/`domains_apply` (als Plan mit DU-Schritt für fehlende DNS-Einträge, auch über MCP und REST).

### Geändert

- Oberfläche an die 0.3-Entwürfe angeglichen; „Domain zuweisen“ setzt fehlende DNS-Einträge per Token selbst; der Assistent nennt im DU-Schritt den DNS-Anbieter einer fremden Domain.

### Behoben

- „Port 53/TCP von außen“ meldete immer „blockiert“ (große TXT-Antwort wird jetzt in 255-Byte-Stücke geteilt).

## [0.2.0] – 2026-12

Zweite Vorabversion mit den Meilensteinen M12 bis M24 (siehe `docs/konzept.md`, Abschnitt 12.1). Neue Migrationen
00016 bis 00027 laufen beim Start automatisch; vorher ein Backup anlegen (siehe `docs/upgrade.md`).

### Hinzugefügt

- **Rolle „Assistent“:** verwaltet jetzt auch Backups (inkl. Wiederherstellung), Zeitpläne und Jobs, Git, Registries, Scan-Richtlinien, Benachrichtigungen, Hosts, HTTPS und Updates (Migration 00028); Zugriffsverwaltung, Terminal, Dateien und Secret-Werte bleiben ausgeschlossen.
- **Oberfläche:** Swarm, Kubernetes und Seitenleiste nach den 0.2-Entwürfen: Benutzerblock unten in der Seitenleiste (Jobs, Freigaben, Benachrichtigungen, Git-Zugangsdaten und Zugriff im Benutzermenü), „Alle Umgebungen · n“, Services und Workloads in der Reihenfolge der Stacks bzw. nach Art und Namespace, kompakter Kubernetes-Diff mit YAML-Pfaden.
- **Oberfläche:** an die Mockups angeglichen: einheitliche Dialoge, Seitenköpfe und Breadcrumbs; Host-Filter mit Labels nur bei Bedarf, kompakte Host-Karten neben dem Editor; „Host hinzufügen“ kompakt bei angedockter Hilfe; Assistent mit Listen/Kursiv, Angebot „Plan erstellen“ unter Handbuch-Antworten und passender rechter Spalte; behoben: Wartungsfenster-Vorschau ignorierte Host-Labels, Podman-Agenten wurden unter Updates als Docker angezeigt.
- **Werkzeug-Abdeckung (M24):** Der KI-Assistent (Chat und MCP) kann jetzt fast alles verwalten, was die API kann – Backup-Ziele (auch SFTP) und Richtlinien, Registries, Scan-Richtlinien und Ausnahmen, Zeitpläne, Benachrichtigungen, Git, Hosts, HTTPS- und Update-Einstellungen –, mit denselben Freigaben, Limits und Audit-Einträgen. Schritte, die nur ein Mensch erledigen darf (Fingerprint bestätigen, Secret eintragen, Agent einrichten), stehen im Plan als „DU“; der Plan wartet dort und läuft danach weiter. Secrets in Plänen werden versiegelt. Das Werkzeug-Inventar steht in `docs/assistent-werkzeuge.md`.
- **Docker Swarm (M21):** Swarms über einen Manager-Node per Agent, Socket oder TCP mit TLS anbinden; die Seitenleiste folgt der Laufzeit der gewählten Umgebung (Swarm: Services, Stacks, Nodes, Netzwerke, Configs & Secrets; Backups und Schwachstellen „nur Docker“); Services skalieren, Image aktualisieren, zurückrollen, pausierte Updates fortsetzen, Tasks und Live-Logs; Node-Verfügbarkeit Active/Pause/Drain; Stacks mit `docker stack deploy` inkl. Editor und Revisionen; Overlay-Netzwerke, Configs und Secrets; neue Rechte `swarm:read`/`swarm:manage`, Audit und Werkzeuge für Assistent und MCP.
- **Kubernetes (M22):** Cluster per API-Server mit Dienstkonto-Token oder per Kubeconfig anbinden (alle oder ausgewählte Namespaces, Verbindungstest mit Rechteprüfung, RBAC-Datei). Neue Seiten Workloads, Pods, Services & Ingress, ConfigMaps & Secrets und Nodes; Pods mit Status (auch CrashLoopBackOff), Restarts und letztem Abbruch; Neustart, Skalieren, YAML, Live-Logs und Terminal (aufgezeichnet, im Audit-Log). „Manifest anwenden“ mit server-seitigem Dry-Run, Diff, server-seitigem Apply (Feldverwalter `con10er`) und Warten auf den Rollout. Werkzeuge für Assistent und MCP. Backups und Scans bleiben Docker vorbehalten.
- **Laufzeiten (M20):** Hosts lassen sich jetzt auch per Docker-TCP mit TLS (ohne Agent) und mit Podman anbinden – über den Agenten, den Podman-Socket auf dem Server oder TCP mit TLS. Die Laufzeit wird automatisch erkannt; neue Seite „Host hinzufügen“ mit Verbindungstest, Listenansicht der Hosts mit Laufzeit-Badges und Laufzeit-Filter. Zugangsdaten werden verschlüsselt gespeichert; Podman ab 4.1.
- **Handbuch (M23):** Integriertes Handbuch auf Deutsch und Englisch mit 12 Kapiteln (Erste Schritte bis Glossar), eingebettet in den Server: Seiten `/handbook` mit Kapiteln, Artikeln, Diagrammen und Druckansicht, Volltextsuche mit markierten Treffern, Glossar und Synonymen, Treffer auch in der Befehlspalette, Hilfe-Panel mit „?“-Knöpfen und „Hilfe zu dieser Seite“, Taste `?` für die Hilfe zur aktuellen Seite. Neue Werkzeuge `handbook.search` und `handbook.read` für Chat und MCP; der Assistent nennt Quellen, im Chat als nummerierte Verweise mit Links. API: `/api/v1/handbook`.
- **HTTPS im Server (M18):** CON10ER kann TLS selbst übernehmen – mit eigenem Zertifikat (Upload oder Dateipfade) oder automatisch per ACME/Let’s Encrypt (HTTP-01, Staging oder eigene ACME-URL, Erneuerung 30 Tage vor Ablauf, „Jetzt erneuern“, Prüfung von Port 80), mit 308-Weiterleitung, optionalem HSTS, TLS 1.2+ und Zertifikatsdetails samt Verlauf. Einstellbar unter Einstellungen → Server & TLS oder fest per `CON10ER_TLS_*`; HTTP auf `CON10ER_LISTEN`, Reverse-Proxys und der Agenten-Tunnel bleiben unverändert.
- **Selbst-Update (M19):** Prüfung der GitHub-Releases (Kanal stabil oder Vorabversionen, täglich, Benachrichtigung `system.update_available`) mit Changelog-Auszug; vor jeder Installation Prüfung der keylosen cosign-Signatur des Release-Workflows. Container werden über einen Hilfscontainer mit gleichen Einstellungen ersetzt und bei fehlschlagendem Healthcheck zurückgerollt, Binaries atomar ersetzt und neu gestartet, optional mit Datenbank-Backup vorher. Agenten aktualisieren sich über den Tunnel selbst. Neues Recht `system:update`.
- **Handbuch:** Podman und Docker-TCP mit TLS vollständig beschrieben; „Host hinzufügen“ und die lokale Umgebung „dieser Server“ in allen Artikeln auf den neuen Stand gebracht; Codex-Anbindung nach der aktuellen Codex-Dokumentation.
- **Stack-Editor (M16):** Die grafische Ansicht ist bearbeitbar: Dienste, Volumes und Netzwerke hinzufügen, Image, Ports, Umgebung, Volumes, Netzwerke, Abhängigkeiten und Neustart-Richtlinie im Inspektor ändern, Knoten frei anordnen (Position wird pro Stack gespeichert). Änderungen gehen direkt in die compose.yaml, Kommentare, Reihenfolge und Formatierung bleiben erhalten. Neu: „Ins Repository übernehmen“ schreibt den Entwurf als Commit direkt auf den Branch oder als neuen Branch mit Pull Request (GitHub, Gitea/Forgejo) bzw. Merge Request (GitLab), auf Wunsch als Entwurf und mit Deploy nach dem Merge. Geschützte Branches und fehlende Schreibrechte werden vorher angezeigt. Auditiert als `git.writeback` und `git.request.merged`.
- **KI-Assistent (M13):** Pläne lassen sich schrittweise freigeben und für ein Wartungsfenster oder einen eigenen Zeitpunkt einplanen (Verschieben, Abbrechen, Verfall nach dem Fenster). Neu sind ein Tageslimit für Aktionen, ein automatisches Backup vor Änderungen und ein Healthcheck mit Zurückrollen nach Deploys. Die Einstellungen sind in Verbindung, Freigabe-Stufen, Ausführungsregeln, Werkzeuge und Not-Aus gegliedert. Die Regeln gelten für MCP, Chat und API gleich.
- **Host-Labels (M14):** Standort und Labels (`schlüssel=wert` oder Tag) pro Umgebung, Filterleiste auf der Hosts-Seite mit Standort und Laufzeit, Filter optional auch in der Seitenleiste; Labels gelten auch als Geltungsbereich für Scan-Richtlinien und Registry-Zugangsdaten.
- **Scan-Richtlinien (M17):** Deploys je Stack, Label oder Standard nur anzeigen, warnen oder blockieren (Critical mit/ohne Fix, High ab N Befunden), Neu-Scan vor dem Deploy, Ausnahmen mit Begründung und Ablaufdatum, Übergehen nur mit Begründung (Recht `scan:override`, im Audit-Log); gilt auch für API, MCP, Git-Webhooks und Auto-Deploy.
- **Registry-Zugangsdaten (M17):** verschlüsselt, für Pulls (Compose, Image laden), Scanner und Update-Prüfung, mit Label-Geltung, eigener CA und Login-Test (Recht `registry:manage`).
- **Backups (M12, M15):** Die eigene Datenbank lässt sich als eingebaute Quelle „CON10ER-Datenbank“ mit Richtlinie, Zeitplan und Aufbewahrung sichern (SQLite online per `VACUUM INTO`, PostgreSQL per `pg_dump --format=custom`), mit Wiederherstellungs-Anleitung für Container, Binary und systemd und automatischer Sicherung vor Updates. Neu sind SFTP-Ziele mit eigenem SSH-Schlüssel und bestätigtem Host-Schlüssel (Warnung bei Änderung), Bind-Mounts von Stacks als Quelle, die Belegung der Ziele sowie eine neu gestaltete Backups-Seite mit Kennzahlen.

### Geändert

- **Release-Signaturen:** Images, SBOM-Attestations und Binaries werden mit cosign 3 im Sigstore-Bundle-Format
  signiert. Zum Prüfen wird cosign 3 benötigt; für 0.1.0 siehe den Hinweis in `docs/release-verifizierung.md`.

### Sicherheit

- Assistent-Konten ändern über die REST-API nichts mehr direkt: Außer Lesen sind nur `POST /approvals` und `POST /approvals/{id}/cancel` erlaubt; jede Änderung läuft als Plan mit Freigabe (vorher konnten Tokens solcher Konten Änderungen an der Freigabe vorbei ausführen).

## [0.1.0] – 2026-12

Erste Vorabversion. Sie fasst die Meilensteine M1 bis M11 zusammen. Bis Version 1.0 können sich
Konfiguration, API und Datenbankschema noch inkompatibel ändern; Hinweise dazu stehen jeweils hier.

### Hinzugefügt

- **Grundlagen und Einzel-Host (M1):** lokale Benutzer mit Argon2id-Passwörtern und serverseitigen Sitzungen,
  vordefinierte Rollen, Audit-Log mit Hash-Kette und Integritätsprüfung, lokaler Docker-Host, Container-Liste und
  -Aktionen, Live-Logs, Weboberfläche (SvelteKit) und OpenAPI-beschriebene REST-API, SQLite oder PostgreSQL.
- **Mehrere Hosts (M2):** `con10er-agent` mit ausgehender WebSocket-Verbindung und gegenseitig geprüftem TLS 1.3
  über eine interne CA, Registrierung per Einmal-Token und CA-Fingerabdruck, Docker-API-Allowlist im Agenten,
  Host- und Container-Statistiken, Web-Terminal in Containern mit Aufzeichnung.
- **Stacks (M3):** Compose-Stacks mit Entwurf, Prüfung und Warnungen bei riskanten Optionen, Deploy-Vorschau,
  Revisionen und Rollback, verschlüsselte Stack-Secrets; Listen für Images, Netzwerke und Volumes.
- **Zugriffskontrolle (M4):** RBAC mit eigenen Rollen, Gruppen und Rollenbindungen pro Umgebung, Dienstkonten und
  API-Tokens mit Ablauf und Berechtigungs-Einschränkung, TOTP, WebAuthn/Passkeys (auch passwortlos),
  Wiederherstellungscodes, 2FA-Pflicht pro Rolle, Step-up-Bestätigung, abgesichertes Host-Terminal und optionale
  Sperre privilegierter Container im Agenten.
- **Git (M5):** Stacks aus Git-Repositories (HTTPS-Token oder SSH-Deploy-Key), Abgleich mit Schutz lokaler
  Änderungen, Webhooks für GitHub, GitLab, Gitea/Forgejo und generisch mit HMAC, Polling und Auto-Deploy.
- **Jobs und Scans (M6):** persistente Job-Warteschlange mit Wiederholungen, Zeitpläne (Cron mit Zeitzone und
  Jitter), Schwachstellen-Scans mit Grype oder Trivy, Prüfung auf Image-Updates, Auto-Update von Stacks, Aufräumen,
  Befehle in Containern, Benachrichtigungen (Webhook, ntfy, Gotify, Slack, Discord, Teams, Matrix, E-Mail) mit Regeln.
- **Backups (M7):** Sicherung von Volumes und Stacks mit restic auf lokale Verzeichnisse, S3, Backblaze B2 oder
  restic-REST-Server; Richtlinien mit Hooks und Aufbewahrung, Snapshots durchsuchen und wiederherstellen.
- **Dateien (M8):** Datei-Browser für Container und Volumes mit Editor, Upload, Download als `tar.gz`, Anlegen,
  Umbenennen und Löschen.
- **KI-Assistent (M9, optional):** Freigabe-System für Änderungen (Pläne mit Diff, Stufen, Vier-Augen-Prinzip,
  Ablauf), MCP-Server unter `/mcp` für Dienstkonten, eingebauter Chat mit einer Anthropic-kompatiblen API und Not-Aus.
- **Enterprise-Login (M10):** OpenID Connect (mehrere Anbieter, Authorization Code mit PKCE) und LDAP/Active
  Directory, Anlage von Konten bei der ersten Anmeldung, Gruppenzuordnung auf Rollen und lokale Gruppen, serverweite
  2FA-Pflicht.
- **Release-Vorbereitung (M11):**
  - Signierte Releases: Multi-Arch-Images `ghcr.io/callmetechie/con10er` und `ghcr.io/callmetechie/con10er-agent`
    (`amd64`, `arm64`) mit keyloser cosign-Signatur, SBOM (SPDX) als Attestation und Build-Provenienz; signierte
    Binaries mit Prüfsummen.
  - `con10er-server -healthcheck` und `HEALTHCHECK` im Server-Image.
  - Betriebsdokumentation: Installation, Konfigurationsreferenz, Reverse-Proxy, Datensicherung, Upgrade,
    Härtungs-Checkliste, Threat-Model, Release-Verifizierung.
  - Tests für den Upgrade-Pfad: schrittweise Migration einer leeren Datenbank, Upgrade einer älteren Datenbank mit
    Daten, gleiche Migrationen für SQLite und PostgreSQL.
- **Oberfläche nach den Entwürfen:** Kopfzeile mit Suche und Befehlspalette (Strg/⌘ K), Freigabe-Glocke und
  Sprachumschalter Deutsch/Englisch; Seitenleiste mit Host-Auswahl, Zählern und Status des Assistenten; Dashboard
  mit Kacheln, CPU/RAM-Verlauf (24 h, 7 und 30 Tage), Aufmerksamkeitsliste und letzter Aktivität; neu gestaltete
  Seiten für Container, Container-Detail, Stack-Editor (Diff, Formatieren, Deploy-Vorschau pro Dienst, „Neu
  erstellen“), Hosts mit Registrierung auf der Seite, Assistent und Assistent-Einstellungen. Deutsche Texte duzen.
- **Härtung:** HSTS (nur bei HTTPS) und `Cross-Origin-Resource-Policy`, API-Anfragen auf 4 MiB begrenzt,
  Ratenbegrenzung für Step-up-2FA, Passwortänderung und das Abschalten von TOTP, gedrosselte Agent-Registrierung,
  Start mit schreibgeschütztem Root-Dateisystem.
- **Upgrade-Pfad:** Migrationen beim Start, auf PostgreSQL unter einer Advisory-Sperre; der Server verweigert den
  Start, wenn das Datenbankschema neuer ist als die eigene Version.

### Sicherheit

- Siehe [Threat-Model](docs/threat-model.md) für Vertrauensgrenzen, Gegenmaßnahmen und bekannte Grenzen.

[Unreleased]: https://github.com/CallMeTechie/CON10ER/compare/v0.3.0...HEAD
[0.3.0]: https://github.com/CallMeTechie/CON10ER/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/CallMeTechie/CON10ER/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/CallMeTechie/CON10ER/releases/tag/v0.1.0
