---
title: Das Vorlagenformat
summary: Wie eine App-Vorlage aufgebaut ist – catalog.yaml, template.yaml mit Parametern und Hinweisen, compose.yaml mit Platzhaltern und Bedingungen.
order: 10
runtimes: [docker]
related: [vorlagen-schreiben/signieren, app-vorlagen/eigene-kataloge, app-vorlagen/installieren]
open_in: /apps
open_in_label: Apps
keywords: [vorlage schreiben, template.yaml, compose.yaml, catalog.yaml, parameter, platzhalter, @if, hostport, volume, password, domain-hinweis, backup-hinweis]
updated: 0.7.0
questions: Wie schreibe ich eine eigene App-Vorlage?
---

Ein Katalog ist ein Verzeichnis (im offiziellen Katalog `catalog/` im Repository, bei eigenen Katalogen ein Git-Repository):

```
catalog.yaml
apps/
  meine-app/
    template.yaml
    compose.yaml
MANIFEST         (beim Signieren erzeugt)
MANIFEST.sig     (beim Signieren erzeugt)
```

Die vollständige Referenz steht in `docs/app-vorlagen.md` im Repository von CON10ER.

## catalog.yaml {#catalog}

```yaml
name: Kanzlei-Katalog
version: "2026.12.1"
description: Vorlagen der Kanzlei-IT
order: [intranet, fristen]   # optional: Reihenfolge der Kacheln
```

## template.yaml {#template}

```yaml
id: intranet                 # gleich dem Verzeichnisnamen
name: Kanzlei-Intranet
description: {de: "Startseite mit Links", en: "Start page with links"}
category: web                # productivity, communication, development, databases, media, smarthome, web, security, operations
icon: {svg: logo.svg, text: KI, color: orange}   # svg optional (Logo im App-Verzeichnis); text und color sind der Ersatz
keywords: [intranet, links]  # zusätzliche Suchbegriffe
homepage: https://example.org
license: MIT                 # Lizenz der App
version: 2                   # Version der Vorlage: bei jeder Änderung erhöhen
appVersion: "1.27.4"
minCon10er: 0.4.0
stackName: intranet          # vorgeschlagener Stack-Name
parameters: [...]
notes: [...]                 # Hinweise über dem Formular
domain: {...}
backup: {...}
resources: {memoryMB: 256, cpus: 1, diskGB: 1}
```

Texte sind entweder ein einfacher String oder `{de: "…", en: "…"}`. Setze Texte mit Komma in Anführungszeichen; CON10ER lehnt unbekannte Schlüssel in Texten ab.

## Parameter {#parameter}

Jeder Parameter ist eine Compose-Variable. Sein `name` (Großbuchstaben, Ziffern, `_`) ist der Name in `${NAME}`.

| type | Bedeutung |
|---|---|
| `string` | Text, optional mit `pattern` (regulärer Ausdruck) und `required` |
| `password` | wird erzeugt (`generate: {length: 32, charset: alnum}`, auch `hex`, `base64url`) und als Secret gespeichert; `showOnce: true` zeigt ihn nach der Installation einmal |
| `number` | ganze Zahl, optional `min` und `max` |
| `bool` | `true` oder `false` |
| `select` | eine der `options` (`value`, `label`) |
| `volume` | Default ist ein Volume aus `volumes:` der compose.yaml oder ein absoluter Pfad; der Nutzer kann einen Host-Pfad wählen |
| `hostport` | optionaler Host-Port (`port` ist der Port im Container, `protocol` ist `tcp` (Standard), `udp` oder `tcp+udp`); leer = nicht veröffentlicht. Die `/udp`-Endung schreibst du in der compose.yaml selbst |

`group: resources` stellt einen Parameter unter **Ressourcen**. `from: domain`, `from: url` und `from: stack` füllt CON10ER selbst (Domain, `https://<domain>`, Stack-Name); das Formular zeigt sie nicht.

## Vorlagen für die CON10ER Cloud {#cloud}

In der CON10ER Cloud gibt es keine Ordner des Hosts und keine Host-Ports. Ob eine Vorlage dort läuft, erkennt CON10ER an der Vorlage selbst; ein eigenes Feld brauchst du nicht.

Ist der Default eines `volume`-Parameters ein Ordner, nenne unter `volumes:` der compose.yaml ein Volume mit dem Namen aus `label`. In der CON10ER Cloud nimmt CON10ER dieses Volume, auf eigenen Hosts weiter den Ordner:

```yaml
# template.yaml
- {name: INBOX, type: volume, label: inbox, default: /srv/inbox}
# compose.yaml
volumes:
  inbox:
```

Mach das nur, wenn die Dateien auch über die Weboberfläche der App hineinkommen. Nur auf eigenen Hosts läuft eine Vorlage, die einen Ordner ohne solches Volume, Docker-Socket, Geräte oder Host-Netz, einen UDP-Port oder `domain.tcp` braucht oder keine `domain.routes` hat. Ein `bool`-Parameter, der nur Zugriff auf den Host einschaltet, bleibt in der CON10ER Cloud aus.

## Logo und Hinweise {#logo}

`icon.svg` nennt eine SVG-Datei im Verzeichnis der App (z. B. `logo.svg`, höchstens 32 KiB). Sie gehört zum Katalog und zur Signatur. CON10ER prüft sie beim Lesen gegen eine Positivliste: nur Formen, Gruppen, Verläufe, Clip-Pfade und Masken mit Geometrie- und Darstellungsattributen; keine Skripte, Event-Attribute, `style`, `class`, Texte, Bilder oder externen Verweise. Ein abgelehntes Logo steht unter den Problemen des Katalogs; die App zeigt dann `text` und `color`. Die Oberfläche zeigt Logos nur als Bild.

`notes` sind Hinweise über dem Installationsformular, etwa für Ports oder USB-Geräte:

```yaml
notes:
  - level: warning              # info oder warning
    text: {de: "…", en: "…"}    # höchstens 600 Zeichen
    handbook: app-vorlagen/besondere-anforderungen#port-53   # optional: Kapitel/Artikel#Anker
```

## compose.yaml {#compose}

Die Datei ist normales Compose mit Variablen. Jede Variable muss ein Parameter sein. Zeilen zwischen `# @if NAME` und `# @endif` bleiben nur, wenn der Parameter gesetzt ist (nicht leer, nicht `false`); `# @if !NAME` kehrt das um. Bedingungen lassen sich schachteln.

```yaml
services:
  web:
    image: nginx:1.27.4-alpine      # immer ein fester Tag
# @if HTTP_PORT
    ports:
      - "${HTTP_PORT}:80"
# @endif
    volumes:
      - ${DATA}:/usr/share/nginx/html
volumes:
  data:
```

Werte schreibt CON10ER nie in die compose.yaml. Sie landen in der `.env` (in einfachen Anführungszeichen) oder als Secret; ein Wert kann die Struktur der Datei nicht ändern.

## Domain- und Backup-Hinweise {#hinweise}

```yaml
domain:
  routes:
    - {service: web, port: 80, login: recommended, note: {de: "…", en: "…"}}
  internal: [db]
  tcp: [mqtt]
backup:
  volumes: [DATA, DB_DATA]
  hooks:
    - service: db
      when: before
      command: [sh, -c, 'pg_dump -U app app > /var/lib/postgresql/con10er-dump.sql']
  retention: {daily: 14, weekly: 8}
  schedule: "0 2 * * *"
```

`login` ist `recommended` (Routen-Login an), `optional` oder `none`. Die erste Route wird die Hauptdomain, weitere Routen Subdomains oder – mit `path` – Pfade.
