---
title: Installation im Detail
summary: Einzel-Host mit SQLite, Betrieb mit PostgreSQL oder ohne Container mit systemd – und wie du prüfst, ob alles läuft.
order: 10
runtimes: [docker]
related: [erste-schritte/installation, betrieb/konfiguration, betrieb/reverse-proxy, betrieb/sicherung]
keywords: [installation, postgresql, sqlite, systemd, binary, compose, image, ghcr, healthz, readyz]
updated: 0.2.0
---

Für den Einstieg reicht die [Schnellinstallation](hb:erste-schritte/installation). Hier stehen die Varianten für den dauerhaften Betrieb.

## Images {#images}

| Image | Inhalt |
|---|---|
| `ghcr.io/callmetechie/con10er` | Server mit Weboberfläche und `docker-compose`, läuft als Nicht-root |
| `ghcr.io/callmetechie/con10er-agent` | Agent für weitere Hosts |

Nutze im Betrieb eine feste Version wie `0.2.0`. Alle Images sind signiert, siehe `docs/release-verifizierung.md` im Repository.

## Mit PostgreSQL {#postgresql}

Für größere Installationen oder eine zentral gesicherte Datenbank setzt du:

```bash .env
CON10ER_DB_DRIVER=postgres
CON10ER_DB_DSN=postgres://con10er:geheim@db:5432/con10er?sslmode=disable
```

Auch mit PostgreSQL braucht der Server sein Datenvolume: Dort liegen `secret.key`, die interne CA und Terminal-Aufzeichnungen. Liegt die Datenbank auf einem anderen Rechner, nutze `sslmode=verify-full`.

> [!HINWEIS]
> Mehrere Server-Instanzen auf derselben Datenbank werden nicht unterstützt.

## Ohne Container (systemd) {#systemd}

Jedes Release enthält signierte Binaries für `linux/amd64` und `linux/arm64`. Lege einen Benutzer `con10er` in der Gruppe `docker` an, setze `CON10ER_DATA_DIR`, `CON10ER_LISTEN` und `CON10ER_PUBLIC_URL` in einer systemd-Unit und starte `/usr/local/bin/con10er-server`. Für Stacks muss `docker-compose` (v2) installiert sein.

## Prüfen {#pruefen}

- `curl -fsS http://127.0.0.1:8080/healthz` antwortet `ok`: der Prozess lebt.
- `curl -fsS http://127.0.0.1:8080/readyz` antwortet `ok`: die Datenbank ist erreichbar und, mit CON10ER Edge als Eingang, die Routen sind aktiv und der Container ist mit den Netzwerken der Stacks verbunden (höchstens 60 Sekunden nach dem Start; bis dahin `edge starting`).
- `docker inspect --format '{{.State.Health.Status}}' con10er` zeigt `healthy`.
