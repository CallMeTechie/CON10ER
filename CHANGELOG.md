# Changelog

Alle nennenswerten Änderungen an CON10ER stehen in dieser Datei. Das Format folgt
[Keep a Changelog](https://keepachangelog.com/de/1.1.0/), die Versionen folgen
[Semantic Versioning](https://semver.org/lang/de/).

## [Unreleased]

### Geändert

- **Release-Signaturen:** Images, SBOM-Attestations und Binaries werden mit cosign 3 im Sigstore-Bundle-Format
  signiert. Zum Prüfen wird cosign 3 benötigt; für 0.1.0 siehe den Hinweis in `docs/release-verifizierung.md`.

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

[Unreleased]: https://github.com/CallMeTechie/CON10ER/compare/v0.1.0...HEAD
[0.1.0]: https://github.com/CallMeTechie/CON10ER/releases/tag/v0.1.0
