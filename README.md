<p align="center"><img src="assets/brand/logo-tagline.svg" alt="CON10ER – Container management, simplified." width="520"></p>

# CON10ER

**Container management, simplified.**

CON10ER ist eine selbst gehostete Plattform zur Verwaltung von Docker-Hosts, Containern und Compose-Stacks –
vom Homelab bis zur professionellen Umgebung.

## Geplanter Funktionsumfang

- Container- und Compose-Stack-Verwaltung über mehrere Docker-Hosts (Agent mit ausgehender mTLS-Verbindung)
- Git-Deployments mit Webhooks und Auto-Sync
- Terminal und Live-Logs
- Datei- und Volume-Browser
- Schwachstellen-Scans mit Grype und Trivy
- Backups mit restic
- Zeitpläne und Job-Automatisierung
- Audit-Log mit Manipulationsschutz
- Anmeldung über lokale Benutzer, OIDC, LDAP, WebAuthn/Passkeys und TOTP, feingranulares RBAC

## Technik

Go (Server und Agent) · SvelteKit 2 / Svelte 5 · SQLite oder PostgreSQL · OpenAPI 3.1

## Dokumentation

- [Konzept & Architektur](docs/konzept.md)
- [Marke & Designvorgaben](docs/brand.md)

## Status

Konzeptphase – noch kein lauffähiger Code.
