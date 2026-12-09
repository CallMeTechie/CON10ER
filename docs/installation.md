# Installation

Diese Anleitung beschreibt den Betrieb von CON10ER mit Containern. Weitere Betriebsdokumente:
[Konfiguration](konfiguration.md) · [Reverse-Proxy](reverse-proxy.md) · [Datensicherung](datensicherung.md) ·
[Upgrade](upgrade.md) · [Härtung](haertung.md) · [Threat-Model](threat-model.md) ·
[Release-Verifizierung](release-verifizierung.md)

## Voraussetzungen

- Linux-Host mit Docker Engine 24 oder neuer und dem Compose-Plugin (`docker compose`), `amd64` oder `arm64`.
- Für Produktion: ein DNS-Name (z. B. `con10er.example.com`) und ein Reverse-Proxy mit TLS. WebAuthn/Passkeys
  funktionieren nur mit einem Hostnamen, nicht mit einer IP-Adresse.
- Optional PostgreSQL 15 oder neuer (getestet mit 17); sonst SQLite im Datenvolume.

**Wichtig:** Wer den Docker-Socket bedienen kann, hat Root-Rechte auf dem Host. Der CON10ER-Server mit eingebundenem
Socket ist deshalb so schützenswert wie ein Root-Zugang (siehe [Threat-Model](threat-model.md)).

## Images

| Image | Inhalt |
|---|---|
| `ghcr.io/callmetechie/con10er` | Server mit eingebetteter Weboberfläche und `docker-compose` (distroless, läuft als `nonroot`) |
| `ghcr.io/callmetechie/con10er-agent` | Agent für weitere Docker-Hosts (distroless, läuft als root, weil der Docker-Socket meist `root:docker 0660` ist) |

Tags: `0.1.0` (genau diese Version), `0.1` (neueste Patch-Version), `latest` (neueste Version); ab 1.0 kommt `1`
(neueste 1.x) hinzu. Für Produktion eine feste Version verwenden; vor 1.0 können Minor-Versionen inkompatibel sein. Alle Images sind signiert; die Prüfung beschreibt
[Release-Verifizierung](release-verifizierung.md).

## Einzel-Host (SQLite)

Der Server verwaltet den Docker-Host, auf dem er läuft. `deploy/docker-compose.yml` aus dem Repository enthält die
empfohlene Konfiguration (Nicht-Root-Benutzer, schreibgeschütztes Root-Dateisystem mit `tmpfs` auf `/tmp`,
`no-new-privileges`, keine Capabilities, Healthcheck aus dem Image):

```bash
mkdir -p /opt/con10er && cd /opt/con10er
curl -fsSLO https://raw.githubusercontent.com/CallMeTechie/con10er/v0.1.0/deploy/docker-compose.yml
cat > .env <<EOF
CON10ER_VERSION=0.1.0
DOCKER_GID=$(stat -c %g /var/run/docker.sock)
CON10ER_PUBLIC_URL=https://con10er.example.com
EOF
docker compose up -d
docker logs con10er 2>&1 | grep setup_token
```

Danach die Weboberfläche öffnen und mit dem **Setup-Token** den ersten Administrator anlegen. Das Token gilt, bis der
erste Benutzer existiert, und wird bei jedem Start neu erzeugt und geloggt, solange es keinen Benutzer gibt. Den
Server bis dahin nicht öffentlich erreichbar machen.

`DOCKER_GID` ist die Gruppen-ID des Docker-Sockets; der Container bekommt diese Gruppe zusätzlich, statt als root zu
laufen. Bei Rootless Docker den Socket-Pfad (`$XDG_RUNTIME_DIR/docker.sock`) entsprechend einbinden.

Nach dem ersten Anmelden:

1. Zweiten Faktor (TOTP oder Passkey) für das Administratorkonto einrichten (**Konto → Sicherheit**).
2. Unter **Einstellungen → Anmeldung** die 2FA-Pflicht einschalten (`local` oder `all`).
3. Die [Härtungs-Checkliste](haertung.md) durchgehen.

### Stacks und Pfade

Stacks werden aus der Datenbank in ein privates Arbeitsverzeichnis geschrieben und mit `docker-compose` gegen den
Ziel-Host ausgeführt. Relative Bind-Mounts (`./config:/config`) zeigen auf dem Ziel-Host auf
`CON10ER_STACKS_HOST_DIR/<stack>` (Standard `/opt/con10er/stacks/<stack>`). Dieses Verzeichnis muss auf dem jeweiligen
Host existieren und die erwarteten Dateien enthalten; der Server selbst braucht es nicht eingebunden.

## Mit PostgreSQL

Für größere Installationen oder wenn die Datenbank zentral gesichert werden soll:

```yaml
services:
  db:
    image: postgres:17-alpine
    restart: unless-stopped
    environment:
      POSTGRES_USER: con10er
      POSTGRES_PASSWORD: ${POSTGRES_PASSWORD:?set POSTGRES_PASSWORD}
      POSTGRES_DB: con10er
    volumes:
      - con10er_pg:/var/lib/postgresql/data
    healthcheck:
      test: ["CMD-SHELL", "pg_isready -U con10er"]
      interval: 5s
      retries: 10

  con10er:
    image: ghcr.io/callmetechie/con10er:${CON10ER_VERSION:-0.1}
    container_name: con10er
    restart: unless-stopped
    depends_on:
      db:
        condition: service_healthy
    ports: ["127.0.0.1:8080:8080"]
    group_add: ["${DOCKER_GID:-999}"]
    environment:
      CON10ER_DB_DRIVER: postgres
      CON10ER_DB_DSN: postgres://con10er:${POSTGRES_PASSWORD}@db:5432/con10er?sslmode=disable
      CON10ER_PUBLIC_URL: ${CON10ER_PUBLIC_URL}
    volumes:
      - con10er_data:/data          # secret.key, interne CA, Aufzeichnungen
      - /var/run/docker.sock:/var/run/docker.sock
    tmpfs: [/tmp]
    read_only: true
    security_opt: [no-new-privileges:true]
    cap_drop: [ALL]

volumes:
  con10er_pg:
  con10er_data:
```

Auch mit PostgreSQL braucht der Server das Datenvolume: Dort liegen der Hauptschlüssel (`secret.key`, falls nicht über
`CON10ER_SECRET_KEY` gesetzt), die interne CA der Agenten und die Terminal-Aufzeichnungen. Liegt die Datenbank auf
einem anderen Rechner, `sslmode=verify-full` verwenden.

Mehrere Server-Instanzen auf derselben PostgreSQL-Datenbank sind **nicht** unterstützt (Job-Runner, Agent-Tunnel und
Sperren leben im Prozess). Migrationen sind dennoch gegen gleichzeitigen Start abgesichert.

## Weitere Hosts mit Agenten

1. Server mit gesetzter `CON10ER_PUBLIC_URL` betreiben; die Agenten müssen diese Adresse erreichen (ausgehend, HTTPS
   bzw. WSS). Auf den Agent-Hosts muss **kein** Port geöffnet werden.
2. In der Oberfläche **Hosts → Host hinzufügen**, Namen vergeben. Angezeigt wird ein `docker run`-Befehl mit
   Einmal-Token (15 Minuten gültig) und dem Fingerabdruck der internen CA.
3. Den Befehl auf dem neuen Host ausführen. Empfohlen ist die Fassung mit fester Version und den Optionen unten:

```bash
docker run -d --name con10er-agent --restart unless-stopped \
  -v /var/run/docker.sock:/var/run/docker.sock \
  -v con10er-agent:/var/lib/con10er-agent \
  --read-only --security-opt no-new-privileges:true \
  -e CON10ER_SERVER_URL=https://con10er.example.com \
  -e CON10ER_ENROLL_TOKEN=<token> \
  -e CON10ER_CA_FINGERPRINT=<fingerabdruck> \
  -e CON10ER_AGENT_DENY_PRIVILEGED=true \
  ghcr.io/callmetechie/con10er-agent:0.1.0
```

Der Agent erzeugt seinen Schlüssel selbst, lässt sich ein Client-Zertifikat (90 Tage, automatische Erneuerung)
ausstellen und baut dann eine ausgehende WebSocket-Verbindung mit eigenem, gegenseitig geprüftem TLS 1.3 auf. Das
Volume `con10er-agent` enthält Schlüssel und Zertifikat; geht es verloren, muss der Host neu registriert werden.

`CON10ER_AGENT_DENY_PRIVILEGED=true` weist privilegierte und hostnahe Container ab. Ohne diese Option kann jeder mit
Rechten zum Anlegen von Containern auf diesem Host faktisch Root werden. Schwachstellen-Scans brauchen den
Docker-Socket und funktionieren mit dieser Option nicht.

Server und Agenten sollten **dieselbe Version** haben; nach einem Server-Upgrade die Agenten nachziehen (siehe
[Upgrade](upgrade.md)).

### Host-Terminal

Eine Shell direkt auf einem Agent-Host ist standardmäßig aus und braucht `CON10ER_AGENT_HOST_SHELL=true` am Agenten,
die Freischaltung der Umgebung durch einen Administrator, eine Rollenbindung mit `host:shell` für diese Umgebung und
eine frische 2FA-Bestätigung. Details im [README](../README.md#host-terminal).

## Ohne Container (systemd)

Jedes Release enthält signierte Binaries für `linux/amd64` und `linux/arm64`
(`con10er-server_<version>_linux_<arch>`, `con10er-agent_<version>_linux_<arch>`). Beispiel für den Server:

```ini
# /etc/systemd/system/con10er.service
[Unit]
Description=CON10ER server
After=network-online.target docker.service
Wants=network-online.target

[Service]
User=con10er
Group=con10er
SupplementaryGroups=docker
Environment=CON10ER_DATA_DIR=/var/lib/con10er
Environment=CON10ER_PUBLIC_URL=https://con10er.example.com
Environment=CON10ER_LISTEN=127.0.0.1:8080
ExecStart=/usr/local/bin/con10er-server
Restart=on-failure
StateDirectory=con10er
StateDirectoryMode=0700
NoNewPrivileges=true
ProtectSystem=strict
ProtectHome=true
PrivateTmp=true
ReadWritePaths=/var/lib/con10er

[Install]
WantedBy=multi-user.target
```

Für Stacks muss `docker-compose` (v2) installiert sein (`CON10ER_COMPOSE_BINARY`, falls nicht im Suchpfad).

## Prüfen

- `curl -fsS http://127.0.0.1:8080/healthz` → `ok` (Prozess lebt)
- `curl -fsS http://127.0.0.1:8080/readyz` → `ok` (Datenbank erreichbar)
- `docker inspect --format '{{.State.Health.Status}}' con10er` → `healthy`
- `GET /api/v1/system/info` liefert Version, Commit, Build-Datum und Datenbank.
