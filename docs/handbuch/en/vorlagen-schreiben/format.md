---
title: The template format
summary: How an app template is built – catalog.yaml, template.yaml with parameters and hints, compose.yaml with placeholders and conditions.
order: 10
runtimes: [docker]
related: [vorlagen-schreiben/signieren, app-vorlagen/eigene-kataloge, app-vorlagen/installieren]
open_in: /apps
open_in_label: Apps
keywords: [write template, template.yaml, compose.yaml, catalog.yaml, parameter, placeholder, @if, hostport, volume, password, domain hint, backup hint]
updated: 0.4.0
questions: How do I write my own app template?
---

A catalog is a directory (for the official catalog `catalog/` in the repository, for your own catalogs a Git repository):

```
catalog.yaml
apps/
  my-app/
    template.yaml
    compose.yaml
MANIFEST         (created when signing)
MANIFEST.sig     (created when signing)
```

The complete reference is `docs/app-vorlagen.md` in the CON10ER repository.

## catalog.yaml {#catalog}

```yaml
name: Company catalog
version: "2026.12.1"
description: Templates of the company IT
order: [intranet, deadlines]   # optional: order of the tiles
```

## template.yaml {#template}

```yaml
id: intranet                 # same as the directory name
name: Company intranet
description: {de: "Startseite mit Links", en: "Start page with links"}
category: web                # productivity, development, databases, media, smarthome, web, security, operations
icon: {text: KI, color: orange}
homepage: https://example.org
license: MIT                 # licence of the app
version: 2                   # version of the template: raise it with every change
appVersion: "1.27.4"
minCon10er: 0.4.0
stackName: intranet          # proposed stack name
parameters: [...]
domain: {...}
backup: {...}
resources: {memoryMB: 256, cpus: 1, diskGB: 1}
```

Texts are either a plain string or `{de: "…", en: "…"}`. Quote texts that contain a comma; CON10ER refuses unknown keys in texts.

## Parameters {#parameter}

Every parameter is a Compose variable. Its `name` (upper-case letters, digits, `_`) is the name in `${NAME}`.

| type | Meaning |
|---|---|
| `string` | text, optionally with `pattern` (regular expression) and `required` |
| `password` | generated (`generate: {length: 32, charset: alnum}`, also `hex`, `base64url`) and stored as a secret; `showOnce: true` shows it once after the installation |
| `number` | whole number, optionally `min` and `max` |
| `bool` | `true` or `false` |
| `select` | one of the `options` (`value`, `label`) |
| `volume` | default is a volume from `volumes:` of compose.yaml or an absolute path; the user may choose a host path |
| `hostport` | optional host port (`port` is the port in the container); empty = not published |

`group: resources` puts a parameter under **Resources**. CON10ER fills `from: domain`, `from: url` and `from: stack` itself (domain, `https://<domain>`, stack name); the form does not show them.

## compose.yaml {#compose}

The file is plain Compose with variables. Every variable must be a parameter. Lines between `# @if NAME` and `# @endif` are kept only when the parameter is set (not empty, not `false`); `# @if !NAME` inverts that. Conditions can be nested.

```yaml
services:
  web:
    image: nginx:1.27.4-alpine      # always a fixed tag
# @if HTTP_PORT
    ports:
      - "${HTTP_PORT}:80"
# @endif
    volumes:
      - ${DATA}:/usr/share/nginx/html
volumes:
  data:
```

CON10ER never writes values into compose.yaml. They go into the `.env` (in single quotes) or become secrets; a value cannot change the structure of the file.

## Domain and backup hints {#hinweise}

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

`login` is `recommended` (route login on), `optional` or `none`. The first route becomes the main domain, further routes subdomains or – with `path` – paths.
