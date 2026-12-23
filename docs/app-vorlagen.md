# App-Vorlagen (M33)

CON10ER installiert Apps aus **Vorlagen** als normale Compose-Stacks. Dieses Dokument beschreibt das
Vorlagenformat, die Signatur der Kataloge und den Ablauf für Betreuer des offiziellen Katalogs. Für Anwender
steht dasselbe im Handbuch (Kapitel „App-Vorlagen“ und „Vorlagen schreiben“).

Code: `internal/appcatalog` (Format, Prüfung, Rendering, Signatur), `catalog/` (offizieller Katalog, per
`embed` im Server), `internal/server/apps*.go` (API), `scripts/sign-catalog`.

## Katalog

```
catalog.yaml          Name, Version ("2026.12"), Beschreibung, optional order: [app-ids]
apps/<id>/template.yaml
apps/<id>/compose.yaml
apps/<id>/logo.svg    optional, Logo der App (siehe icon.svg)
LOGOS.md              Herkunft und Lizenz der Logos (gehört nicht zum signierten Katalog)
MANIFEST              SHA-256 jeder Datei (erzeugt)
MANIFEST.sig          ed25519-Signatur von MANIFEST (erzeugt)
```

Zum Katalog gehören `catalog.yaml`, `MANIFEST`, `MANIFEST.sig` und alle Dateien unter `apps/` (ohne
versteckte Dateien). Grenzen: 1000 Dateien, 4 MiB gesamt, 200 Vorlagen, 64 KiB je Vorlagendatei.

## template.yaml

| Feld | Pflicht | Bedeutung |
|---|---|---|
| `id` | ja | `[a-z0-9-]`, gleich dem Verzeichnisnamen |
| `name` | ja | Anzeigename (max. 60 Zeichen) |
| `description` | ja | kurzer Text der Kachel, `{de, en}` |
| `details` | | längerer Text |
| `category` | ja | `productivity`, `communication`, `development`, `databases`, `media`, `smarthome`, `web`, `security`, `operations` |
| `icon` | ja | `{svg: logo.svg, text: 1–3 Großbuchstaben, color: blue, green, royal, forest, indigo, cyan, steel, red, slate, sky, purple, ocean, orange, gray}`; `svg` optional (Datei im App-Verzeichnis, siehe „Logos“), `text`/`color` sind der Ersatz |
| `keywords` | | bis 20 zusätzliche Suchbegriffe |
| `notes` | | Hinweise über dem Formular: `[{level: info\|warning, text: {de, en}, handbook: kapitel/artikel#anker}]`; Links prüft `TestAppCatalogNotes` |
| `homepage` | | https-URL der App |
| `license` | | Lizenz der App (SPDX) |
| `version` | ja | Version der **Vorlage**, ganze Zahl ≥ 1; bei jeder Änderung erhöhen (Update-Hinweis) |
| `appVersion` | ja | Version der App (Anzeige) |
| `minCon10er` | | kleinste CON10ER-Version (`0.4.0`) |
| `stackName` | | vorgeschlagener Stack-Name (Default: `id`) |
| `parameters` | | Liste der Parameter |
| `domain` | | Domain-Hinweise |
| `backup` | | Backup-Hinweise |
| `resources` | | Empfehlungen `{memoryMB, cpus, diskGB, note}` |

Texte sind ein String oder `{de: "…", en: "…"}`. Unbekannte Felder und unbekannte Schlüssel in Texten sind
Fehler (ein Komma in einer ungequoteten Flow-Map würde einen Text sonst abschneiden).

### Parameter

```yaml
- name: PAPERLESS_TIME_ZONE     # Compose-Variable, [A-Z][A-Z0-9_]*
  type: string                  # string, password, number, bool, select, volume, hostport
  label: {de: Zeitzone, en: Time zone}
  description: {de: …, en: …}
  group: values                 # values (Werte) oder resources (Ressourcen)
  default: Europe/Berlin
  required: true
  pattern: "[A-Za-z_]+(/[A-Za-z0-9_+-]+)*"   # ganzer Wert muss passen
```

| Typ | Regeln |
|---|---|
| `string` | max. 512 Zeichen, keine Steuerzeichen, keine einfachen Anführungszeichen, optional `pattern` |
| `password` | `generate: {length: 12–256, charset: alnum \| hex \| base64url}`; wird als Stack-Secret gespeichert, nie in `.env`; `showOnce: true` gibt den Wert einmal in der Antwort der Installation zurück. `optional: true` (ab 0.12.0, statt `generate`): Der Wert kommt vom Benutzer, z. B. ein Einmal-Code eines anderen Produkts; das Formular fragt danach, leer bleibt leer (`@if NAME` ist dann aus) |
| `number` | ganze Zahl, `min`, `max` |
| `bool` | `true`/`false` |
| `select` | `options: [{value, label}]` |
| `volume` | Default ist der Name eines Volumes aus `volumes:` der compose.yaml oder ein absoluter Host-Pfad. Andere Werte: nur ein absoluter Pfad ohne `..` und nicht unter `/`, `/etc`, `/proc`, `/sys`, `/dev`, `/boot`, `/root`, `/run`, `/var/run`, `/var/lib/docker`, `/usr`, `/bin`, `/sbin`, `/lib`, keine Sockets |
| `hostport` | leer = nicht veröffentlicht, sonst 1–65535; `port` = Port im Container, `service` = Dienst, `protocol` = `tcp` (Standard), `udp` oder `tcp+udp`. `type: hostport` + `protocol` sind die Markierung, an der die Portprüfung bei der Installation die Host-Ports einer Vorlage findet (API: `AppParameter.protocol`) |

Berechnete Parameter (`type: string`, nicht im Formular): `from: domain` (gewählte Domain), `from: url`
(`https://<domain>`), `from: stack` (Stack-Name).

### compose.yaml

Normales Compose. Jede Variable (`${NAME}`, `${NAME:-x}`, `$NAME`) muss ein Parameter sein; `$$` ist ein
wörtliches Dollarzeichen. Bedingte Blöcke:

```yaml
# @if WEB_PORT
    ports:
      - "${WEB_PORT}:8000"
# @endif
# @if !WEB_PORT
    …
# @endif
```

Ein Block bleibt, wenn der Parameter gesetzt ist (nicht leer, nicht `false`, nicht `0`); `!` kehrt um;
Blöcke lassen sich schachteln. Die Marker-Zeilen fallen weg.

**Sicherheit:** CON10ER schreibt keinen Wert in die compose.yaml. Werte landen in der `.env` des Stacks als
`NAME='wert'` (Compose liest einfach gequotete Werte wörtlich, ohne Interpolation), Passwörter als
verschlüsselte Secrets, die Compose als Umgebungsvariablen bekommt. Die einzige Textoperation auf der
compose.yaml sind die `@if`-Blöcke, die ganze Zeilen der Vorlage behalten oder entfernen. Ein Wert kann die
Struktur der Datei daher nicht ändern (Test: `TestRenderInjection`).

Images immer mit festem Tag; `TestOfficialCatalog` lehnt `latest` und fehlende Tags im offiziellen Katalog ab.

### Domain-Hinweise

```yaml
domain:
  routes:
    - service: webserver
      port: 8000
      path: /              # optional; ein anderer Pfad wird eine Pfad-Route
      login: optional      # recommended (Routen-Login an), optional, none
      note: {de: …, en: …}
  internal: [db, broker]   # nie veröffentlichen
  tcp: [mosquitto]         # über einen TCP-Port erreichbar
```

Die Hinweise steuern die vorhandene Domains-Engine (`internal/domains`): erste Route Hauptdomain, weitere
Subdomains oder Pfade, `internal` bleibt intern. Vorschlag für die Domain: `<stack>.<zone>` mit der ersten
DNS-Zone des Mandanten.

### Backup-Hinweise

```yaml
backup:
  volumes: [PAPERLESS_DATA, PAPERLESS_PGDATA]   # Volume-Parameter (Anzeige)
  hooks:
    - service: db
      when: before          # before oder after
      command: [sh, -c, 'pg_dump -U paperless paperless > /var/lib/postgresql/con10er-dump.sql']
      timeout: 600
      note: {de: Datenbank per pg_dump vor dem Backup, en: …}
  retention: {daily: 14, weekly: 8, monthly: 0}
  schedule: "0 2 * * *"     # Default täglich 02:00 (Europe/Berlin)
```

Die Richtlinie sichert den ganzen Stack; Hooks laufen per `exec` im Container `<stack>-<service>-1`.

## Vorlagen in der CON10ER Cloud

Das Format hat dafür bewusst **kein Feld**: `template.yaml` wird mit `KnownFields` gelesen, ältere Versionen würden eine
Vorlage mit einem neuen Feld ablehnen. `internal/appcatalog/cloud.go` leitet beim Lesen aus der Vorlage ab:

- **Ordner wird Volume:** Ist der Default eines `volume`-Parameters ein Host-Ordner und deklariert `volumes:` der compose.yaml ein
  Volume mit dem Namen aus `label` (in beiden Sprachen gleich), nimmt CON10ER in der Cloud dieses Volume. Auf eigenen Hosts bleibt
  der Ordner. Nur eintragen, wenn die Daten auch über die Weboberfläche der App hineinkommen.
- **Nur auf eigenen Hosts** läuft eine Vorlage mit Host-Ordner ohne solches Volume, mit `domain.tcp` oder einem UDP-Host-Port, ohne
  `domain.routes` oder mit etwas, das die Cloud-Prüfung sperrt (Docker-Socket, Geräte, Host-Netz, feste Host-Mounts …). Das gilt
  auch für einen optionalen Textparameter, der ein Gerät einschaltet.
- **Schalter:** Ein `bool`, der nur Zugriff auf den Host einschaltet, bleibt in der Cloud aus.
- **Nicht im Formular** (`cloudHidden` in der API): `volume`, `hostport`, `group: resources` und solche Schalter; dazu Schalter, die feste Host-Ports veröffentlichen, und Texte, die nur zu einem solchen Schalter gehören.

`TestOfficialCatalogCloud` schickt jede Vorlage durch die Compose-Prüfung für Cloud-Stacks; die Liste der übrigen steht dort in
`ownHostsOnly`. Installation und Vorschau mit Ziel `cloud` lehnen sie mit 422 `cloud_app_unsupported` ab. Ohne eigene Domain-Angabe
rendert CON10ER die Vorlage mit der automatischen Adresse; weitere Dienste mit eigener Subdomain (Element Web bei Matrix) gibt es
nur mit eigener Domain.

## Logos

`icon.svg` verweist auf eine SVG-Datei im Verzeichnis der App (`[a-z0-9_-]+\.svg`, höchstens 32 KiB). `appcatalog.CheckSVG`
prüft sie beim Lesen des Katalogs gegen eine Positivliste (Elemente `svg g defs symbol use title desc path rect circle
ellipse line polyline polygon linearGradient radialGradient stop clipPath mask`, nur Geometrie- und Darstellungsattribute,
`href` nur `#id`, `url(#id)`, keine `style`/`class`, keine DOCTYPE/Entities, keine Texte). Ein abgelehntes oder fehlendes
Logo ist ein Problem des Katalogs; die App bleibt mit `text`/`color` nutzbar. Die API liefert `icon.logoUrl`
(`GET /apps/{appId}/logo?v=<hash>`, `image/svg+xml`, `Cache-Control: private, max-age=86400`, API-CSP `default-src 'none'`);
die Oberfläche zeigt Logos nur als `<img>`. Herkunft und Lizenz jedes Logos stehen in `catalog/LOGOS.md`. Logos
optimieren: svgo (`convertStyleToAttrs`, `inlineStyles`), danach `style`, `class`, `font-*`, `aria-*`, `xml:space` entfernen.

## Signatur

- `MANIFEST`: erste Zeile `con10er-app-catalog 1`, dann je Datei `sha256:<hex>  <pfad>`, nach Pfad sortiert,
  ohne `MANIFEST` und `MANIFEST.sig`.
- `MANIFEST.sig`: `ed25519 <key-id> <base64-signatur>`; die Schlüssel-ID sind die ersten 8 Byte der SHA-256
  des öffentlichen Schlüssels (hex).
- Prüfung: Schlüssel-ID muss zu einem vertrauten Schlüssel gehören, Signatur muss stimmen, und `MANIFEST`
  muss exakt zu den vorhandenen Dateien passen (keine Datei mehr, weniger oder anders).
- Offizieller Katalog: Signatur Pflicht; Schlüssel in `internal/appcatalog/keys.go` (`OfficialKeys`, nur
  öffentliche Schlüssel). Ein ungültiger Katalog wird nicht benutzt.
- Kataloge aus Git: mit eingetragenem Schlüssel Pflicht, ohne Schlüssel „nicht signiert“ (sichtbarer Hinweis).
  Ein Refresh, der die Prüfung nicht besteht, ändert nichts; der letzte gültige Stand bleibt.

### Signieren (Betreuer)

```
scripts/sign-catalog keygen ~/.config/con10er/catalog.key   # einmalig, außerhalb des Repositorys
scripts/sign-catalog sign -key ~/.config/con10er/catalog.key  # nach jeder Änderung an catalog/
scripts/sign-catalog verify                                  # prüft gegen OfficialKeys
scripts/sign-catalog bundle -out catalog.json                 # Bündel für CON10ER_APP_CATALOG_URL
```

`keygen` weigert sich, den privaten Schlüssel im Git-Arbeitsverzeichnis abzulegen. Statt `-key` kann
`CON10ER_CATALOG_KEY` den PEM-Text enthalten (CI-Secret).

Wer Vorlagen ohne Schlüssel vorbereitet, schreibt nur `MANIFEST` neu: `scripts/sign-catalog manifest`. Dann prüfen
`TestOfficialCatalog` (Vorlagen, Logos, MANIFEST passt zu den Dateien) und die Server-Tests (signieren den Katalog für
den Test mit dem Testschlüssel) alles außer der Signatur; nur `TestOfficialCatalogSignature` schlägt fehl, bis ein
Betreuer mit `scripts/sign-catalog sign -key …` signiert. Ein nicht passend signierter offizieller Katalog wird vom
Server nicht benutzt – vor einem Release also immer signieren.

**Schlüsselwechsel:** neuen öffentlichen Schlüssel zu `OfficialKeys` hinzufügen, mit dem neuen Schlüssel
signieren, alten Schlüssel entfernen, sobald kein unterstütztes Release ihn mehr braucht.

Für Tests liegt ein **Testschlüssel** in `internal/appcatalog/testdata/test-catalog.key`. Er signiert nur
Test-Kataloge und steht nicht in `OfficialKeys`.

## Aktualisierung des offiziellen Katalogs

Der eingebettete Katalog kommt mit jedem Release. Optional lädt CON10ER alle sechs Stunden ein signiertes
Bündel von `CON10ER_APP_CATALOG_URL` (https, JSON `{"files": {"<pfad>": "<inhalt>"}}`, erzeugt mit
`scripts/sign-catalog bundle`). Es wird nur genommen, wenn die Signatur gegen `OfficialKeys` stimmt und
`version` in `catalog.yaml` neuer ist; es wird in der Datenbank (Einstellung `apps.official_catalog`)
gespeichert und beim nächsten Start wieder geprüft. Plattform-Admins lösen es mit
`POST /api/v1/app-catalogs/official/refresh` sofort aus.

## Installation und Updates

`POST /apps/{appId}/install` rendert die Vorlage, legt den Stack an (Entwurf = compose.yaml und .env),
speichert Passwörter als Secrets, richtet die Domain ein (Domains-Engine, ohne Deploy), legt optional
Backup-Richtlinie und Zeitplan an und deployt über den normalen Weg (Revision 1, Scan-Richtlinie,
Vier-Augen-Regel `deploy`). `app_installs` merkt sich Quelle, Vorlage, Version, die nicht geheimen Werte und
den Hash der gerenderten compose.yaml.

Ist im Katalog eine höhere `version` da, zeigen `GET /app-updates` und `GET /stacks/{id}/app` das Update mit
dem Diff (aktueller Entwurf gegen neu gerenderte Version, gleiche Werte, vorhandene Secrets bleiben, neue
werden erzeugt). `POST /stacks/{id}/app/update` übernimmt es als Entwurf und deployt es als neue Revision.

## Rechte und Lizenz

- Katalog lesen: angemeldet; Vorschau `stack:read`, Installation `stack:write` (+ `stack:deploy`,
  `proxy:manage` für die Domain, `backup:manage` und `job:manage` für die Backup-Richtlinie).
- Kataloge aus Git: `git:manage` und der Lizenzwert `app_catalog_git` (Pro). Ohne Lizenz bleiben sie sichtbar,
  lassen sich aber nicht ändern, neu lesen oder für neue Installationen nutzen.
- Kataloge aus Git gehören einem Mandanten (`app_catalog_sources.tenant_id`); Zugangsdaten nur aus demselben
  Mandanten. Installationen folgen dem Mandanten ihres Stacks.

## Eigenes Image: Dev-Box

Die Vorlage `dev-box` nutzt als einzige ein Image aus diesem Repository (`images/dev-box`). `release.yml` baut es mit
jedem Release als `ghcr.io/callmetechie/con10er-dev-box:<version>`; die Vorlage nennt eine feste Version.

- **Neue Version:** `image:` in compose.yaml, `appVersion` und `minCon10er` auf die Version des nächsten Releases setzen
  (`TestDevBox` verlangt, dass sie gleich sind) und `version` erhöhen, dann signieren. Bis zu diesem Release gibt es das
  Image noch nicht. Server mit älterer Version bieten die Vorlage wegen `minCon10er` nicht an. Heißt das Release am Ende
  anders, hält der Schritt „Image of the Dev-Box template“ es an.
- **Beim ersten Release** legt GitHub das Paket `con10er-dev-box` privat an. Stell es in den Paket-Einstellungen einmal
  auf öffentlich, sonst kann niemand die App installieren (der Release-Workflow warnt davor).
- **Ohne Änderung** bleibt die Vorlage bei der alten Version; deren Image gibt es weiter. Damit Debian-Updates ankommen,
  hebt man sie bei jedem Release an, das ohnehin signiert wird.
- **GateControl-Agent:** Version und Prüfsummen (amd64, arm64) stehen oben im Dockerfile, die Werte in `SHA256SUMS` des
  Agent-Releases.
- **Claude Code** gehört nicht ins Image: Der Container lädt es beim ersten Start mit dem unveränderten Installer von
  Anthropic. Name und Logo der App bleiben neutral; im Text darf stehen, dass sie dafür vorbereitet ist.
- **Testen:** `docker build -f images/dev-box/Dockerfile -t dev-box .` und `scripts/test-dev-box.sh dev-box`.
