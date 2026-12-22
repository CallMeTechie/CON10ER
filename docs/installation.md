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

Tags: `0.10.0` (genau diese Version), `0.10` (neueste Patch-Version), `latest` (neueste Version); ab 1.0 kommt `1`
(neueste 1.x) hinzu. Für Produktion eine feste Version verwenden; vor 1.0 können Minor-Versionen inkompatibel sein. Alle Images sind signiert; die Prüfung beschreibt
[Release-Verifizierung](release-verifizierung.md).

## Installationsskript

Für einen Einzel-Host mit SQLite erledigt `scripts/install.sh` (POSIX `sh`) alle Schritte des nächsten Abschnitts:

```bash
curl -fsSL https://con10er.com/install.sh | sh                 # fragt Port, Domain, Ports 80/443, nur lokal
curl -fsSL https://con10er.com/install.sh | sh -s -- --yes     # ohne Rückfragen
sh install.sh [--dir /opt/con10er] [--port 8080] [--bind ADRESSE | --local] \
              [--domain con10er.example.com] [--edge] [--ipv6 | --no-ipv6] [--version vX.Y.Z] [--yes] [--update]
```

Das Skript vor dem Ausführen ansehen (`curl -fsSLO https://con10er.com/install.sh && less install.sh`). Es hängt an
jedem Release als Asset `install.sh`, zusammen mit `compose.yaml` (= `deploy/docker-compose.yml` mit der Version des
Releases als Standard); beide stehen im signierten `SHA256SUMS` (Prüfung siehe
[Release-Verifizierung](release-verifizierung.md)).

Ablauf:

1. Prüft Linux (`amd64`/`arm64`), root bzw. `sudo` oder Gruppe `docker`, `docker` und `docker compose` (v2). Docker
   installiert es nicht; es verweist auf die Anleitung.
2. Ermittelt die neueste Version über `https://api.github.com/repos/CallMeTechie/CON10ER/releases/latest` (oder
   `--version`), lädt `compose.yaml` und `SHA256SUMS` des Releases (nur HTTPS) und bricht bei falscher Prüfsumme ab,
   bevor etwas geändert wird.
3. Neuinstallation: legt `<dir>` (Standard `/opt/con10er`) und `<dir>/data` (Eigentümer `65532`, Rechte `700`) an und
   schreibt `<dir>/.env` (Rechte `600`) mit `CON10ER_VERSION`, `CON10ER_BIND`, `CON10ER_PORT`, `CON10ER_DATA`, `CON10ER_PUBLIC_URL`
   (`https://<domain>` mit `--domain`), `DOCKER_GID`, `CON10ER_COMPOSE_SHA256` und einem neu erzeugten
   `CON10ER_SECRET_KEY`. Eine vorhandene `.env` oder vorhandene Daten ohne `.env` fasst es nicht an.
   `--edge` legt zusätzlich `compose.edge.yaml` an (`COMPOSE_FILE` in der `.env`): CON10ER Edge lauscht im Container
   auf `:80`/`:443` (`CON10ER_EDGE_HTTP_ADDR`/`_HTTPS_ADDR`), der Host veröffentlicht `CON10ER_EDGE_HTTP_PORT` und
   `CON10ER_EDGE_HTTPS_PORT` (Standard 80 und 443, beim Installieren aus der Umgebung übernommen) dorthin. Das HTTPS im
   Server (**Einstellungen → Server & TLS**) ist mit Port 443/80 vorbelegt (`CON10ER_TLS_PORT`/`_HTTP_PORT` ohne
   `CON10ER_TLS_MODE`) und teilt die Ports mit Edge. Der Container bleibt Benutzer 65532 ohne Capabilities; Ports unter
   1024 erlaubt `net.ipv4.ip_unprivileged_port_start=0` im Netz-Namespace des Containers (bei Docker Standard, in der
   Datei ausdrücklich gesetzt). Danach den Eingang unter **Domains → Eingang** auf CON10ER Edge stellen; das Skript
   weist darauf hin. Sind die Ports belegt, warnt das Skript und lässt Edge weg. Bis HTTPS bzw. der Eingang in der
   Oberfläche eingeschaltet ist, lauscht CON10ER im Container nur auf `:8080` (HTTP); 80/443 antworten vorher nicht.
   `CON10ER_BIND` ist die Host-Adresse, auf der Docker den Port der Weboberfläche veröffentlicht: ohne `--domain` und
   `--edge` leer (alle Adressen, IPv4 und IPv6, wie bisher), mit `--domain` oder `--edge` `127.0.0.1`, damit Anmeldedaten
   bis zum Einschalten von HTTPS nicht unverschlüsselt über das Internet gehen (Zugriff per
   `ssh -L 8080:127.0.0.1:8080 <benutzer>@<server>` und `http://localhost:8080`; das Skript nennt den Befehl).
   `--bind ADRESSE` (z. B. `192.168.1.10`, `::1`, `all` für alle) bzw. `--local` (= `127.0.0.1`) überschreiben den
   Standard. Docker veröffentlicht Ports an `ufw`/`firewalld` vorbei (DNAT vor den Filterregeln des Hosts); die
   Bind-Adresse ist deshalb die eigentliche Absicherung.
   Kann Docker es (ab Version 28, IPv6 auf dem Host), legt das Skript `compose.ipv6.yaml` an, siehe [IPv6](#ipv6);
   `--no-ipv6` lässt es weg.
4. `docker compose pull`, `docker compose up -d`, wartet bis `con10er-server -healthcheck` im Container erfolgreich ist
   (höchstens 3 Minuten) und gibt die Adresse und das Setup-Token aus (das Token nur auf einem Terminal, sonst den
   Befehl dafür). Den Hauptschlüssel gibt es nie aus.
5. Erneuter Aufruf oder `--update`: erkennt die Installation an der `.env`, liest die laufende Version
   (`con10er-server -version` im Container), zeigt sie und die neue Version und aktualisiert erst nach Bestätigung
   bzw. mit `--yes`: neue `compose.yaml` (alte als `compose.yaml.bak`; von Hand geänderte bleibt, die neue kommt als
   `compose.yaml.new`), `CON10ER_VERSION` setzen, `pull`, `up -d`, Gesundheit prüfen. Ein Downgrade lehnt es ab. Nach
   einem Selbst-Update aus der Oberfläche gleicht es `CON10ER_VERSION` an die laufende Version an. Die Bind-Adresse
   ändert ein Update nicht; `--bind`/`--local` stellen sie ausdrücklich um (nur `CON10ER_BIND`/`CON10ER_PORT` in der
   `.env`, Rechte bleiben `600`). Eine ältere `.env` mit `CON10ER_PORT=ADRESSE:PORT` (Workaround vor 0.4.1) teilt es in
   `CON10ER_BIND` und `CON10ER_PORT` auf, sobald die `compose.yaml` `CON10ER_BIND` kennt; eine eigene oder von Hand
   geänderte `compose.yaml` ohne `CON10ER_BIND` behält die Adresse in `CON10ER_PORT`. Läuft eine Installation mit
   `--edge` auf allen Adressen, warnt das Skript bei jedem Aufruf und nennt den Befehl zum Umstellen
   (`… | sh -s -- --update --local`). Docker-Netze ändert ein Update nur mit `--ipv6` bzw. `--no-ipv6`; sonst nennt das
   Skript den Befehl, wenn CON10ER ein Netz mit IPv6 gebrauchen könnte.

Ohne Terminal (Automatisierung) ist `--yes` Pflicht. Rootless Docker und PostgreSQL richtet das Skript nicht ein; dafür
die folgenden Abschnitte. Getestet wird es mit `scripts/test-install.sh` (lokales Fake-Release über HTTPS und lokale
Registry, Installation, zweiter Lauf, Update, falsche Prüfsumme, Downgrade, Bind-Adresse (Standard, Aufteilen von
`CON10ER_PORT=127.0.0.1:<port>`, `--bind`, URLs beim Update) und `--edge` mit Domain auf hohen Ports (nur `127.0.0.1`,
Warnung bei `--bind all`):
eigenes HTTPS allein und geteilt mit CON10ER Edge, `--ipv6`/`--no-ipv6` mit einem fremden Container im Standardnetz, Weiterleitung und Anmeldung über `https://<domain>`; Ports per
`CON10ER_TEST_EDGE_HTTP_PORT`/`_HTTPS_PORT`, Image per `CON10ER_TEST_IMAGE_EDGE`).

### IPv6

Docker veröffentlicht Ports auch auf `[::]`. Hat der Container keine IPv6-Adresse, nimmt `docker-proxy` diese
Verbindungen an, und CON10ER sieht statt des Besuchers die Gateway-Adresse des Docker-Netzes: Rate-Limits,
Anmeldesperren, IP-Freigaben und Logs unterscheiden IPv6-Besucher dann nicht. **Domains → Eingang** zeigt einen
Hinweis, wenn das vorkommt. Abhilfe ist ein **zusätzliches** Netz mit IPv6:

```bash
curl -fsSL https://con10er.com/install.sh | sh -s -- --update --ipv6      # zurück: --no-ipv6
```

Das Skript probiert erst, ob Docker ein solches Netz anlegen kann, schreibt dann `compose.ipv6.yaml` und nimmt die Datei
in `COMPOSE_FILE` auf (`.env`). Von Hand, ab Docker 28:

```yaml
# compose.ipv6.yaml, dazu in der .env: COMPOSE_FILE=compose.yaml:compose.ipv6.yaml
services:
  con10er:
    networks:
      default: {}
      ipv6: {}
networks:
  ipv6:
    enable_ipv6: true
```

- Der Docker-Daemon startet nicht neu. `docker compose up -d` erstellt nur den Container von CON10ER neu (kurze
  Unterbrechung); das Standardnetz und fremde Container darin bleiben.
- `enable_ipv6` **nicht** am vorhandenen Standardnetz setzen: Compose muss das Netz dafür löschen und neu anlegen. Hängen
  andere Container daran, schlägt das fehl und CON10ER bleibt gestoppt.
- Mit IPv6 erkennt CON10ER auch die öffentliche IPv6-Adresse des Hosts und trägt sie als AAAA in selbst gepflegte
  DNS-Zonen ein. Vorher 80/443 für IPv6 in der Firewall freigeben.
- Älteres Docker oder ein Host ohne IPv6: Das Skript ändert nichts, Installation und Update laufen normal weiter.
  Mit Rootless Docker kommen alle Besucher über das Gateway an, das zusätzliche Netz hilft dort nicht.

## Einzel-Host (SQLite)

Der Server verwaltet den Docker-Host, auf dem er läuft. `deploy/docker-compose.yml` aus dem Repository enthält die
empfohlene Konfiguration (Nicht-Root-Benutzer, schreibgeschütztes Root-Dateisystem mit `tmpfs` auf `/tmp`,
`no-new-privileges`, keine Capabilities, Healthcheck aus dem Image):

```bash
mkdir -p /opt/con10er && cd /opt/con10er
curl -fsSLO https://raw.githubusercontent.com/CallMeTechie/con10er/v0.1.0/deploy/docker-compose.yml
cat > .env <<EOF
CON10ER_VERSION=0.10.0
DOCKER_GID=$(stat -c %g /var/run/docker.sock)
CON10ER_PUBLIC_URL=https://con10er.example.com
CON10ER_BIND=127.0.0.1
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
    image: ghcr.io/callmetechie/con10er:${CON10ER_VERSION:-0.4}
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
  ghcr.io/callmetechie/con10er-agent:0.10.0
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
- `curl -fsS http://127.0.0.1:8080/readyz` → `ok` (Datenbank erreichbar; mit CON10ER Edge außerdem Routen aktiv und Stack-Netzwerke verbunden, höchstens 60 s nach dem Start)
- `docker inspect --format '{{.State.Health.Status}}' con10er` → `healthy`
- `GET /api/v1/system/info` liefert Version, Commit, Build-Datum und Datenbank.
