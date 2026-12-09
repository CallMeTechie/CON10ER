# Changelog

Alle nennenswerten Änderungen an CON10ER stehen in dieser Datei. Das Format folgt
[Keep a Changelog](https://keepachangelog.com/de/1.1.0/), die Versionen folgen
[Semantic Versioning](https://semver.org/lang/de/).

## [Unreleased]

## [1.0.0] – 2026-12

Erste stabile Version. Sie fasst die Meilensteine M1 bis M11 zusammen.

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
- **Release 1.0 (M11):**
  - Signierte Releases: Multi-Arch-Images `ghcr.io/callmetechie/con10er` und `ghcr.io/callmetechie/con10er-agent`
    (`amd64`, `arm64`) mit keyloser cosign-Signatur, SBOM (SPDX) als Attestation und Build-Provenienz; signierte
    Binaries mit Prüfsummen.
  - `con10er-server -healthcheck` und `HEALTHCHECK` im Server-Image.
  - Betriebsdokumentation: Installation, Konfigurationsreferenz, Reverse-Proxy, Datensicherung, Upgrade,
    Härtungs-Checkliste, Threat-Model, Release-Verifizierung.
  - Tests für den Upgrade-Pfad: schrittweise Migration einer leeren Datenbank, Upgrade einer älteren Datenbank mit
    Daten, gleiche Migrationen für SQLite und PostgreSQL.

### Geändert

- Der Server verweigert den Start, wenn das Datenbankschema neuer ist als die eigene Version (kein stilles Arbeiten
  nach einem Downgrade).
- Migrationen auf PostgreSQL laufen unter einer Advisory-Sperre.
- `Strict-Transport-Security` und `Cross-Origin-Resource-Policy` werden gesetzt; HSTS nur bei HTTPS-Anfragen.
- API-Anfragen sind auf 4 MiB begrenzt (Datei-Schreiben und Uploads behalten ihre eigenen Limits).
- Step-up-2FA, Passwortänderung und das Abschalten von TOTP sind pro Konto ratenbegrenzt; fehlgeschlagene
  Agent-Registrierungen werden gedrosselt.
- Das Server-Image heißt `ghcr.io/callmetechie/con10er` (vorher `con10er-server` in der Compose-Datei).
- `deploy/docker-compose.yml` bindet ein `tmpfs` auf `/tmp` ein und setzt `CON10ER_PUBLIC_URL`.

### Behoben

- Mit schreibgeschütztem Root-Dateisystem ohne beschreibbares `/tmp` startete der Server nicht (Socket-Verzeichnis
  der Agenten); er weicht jetzt auf das Datenverzeichnis aus.
- Gruppen-Sync brach auf PostgreSQL ab, wenn eine synchronisierte Rollenbindung schon lokal existierte.

### Sicherheit

- Siehe [Threat-Model](docs/threat-model.md) für Vertrauensgrenzen, Gegenmaßnahmen und bekannte Grenzen.

[Unreleased]: https://github.com/CallMeTechie/con10er/compare/v1.0.0...HEAD
[1.0.0]: https://github.com/CallMeTechie/con10er/releases/tag/v1.0.0
