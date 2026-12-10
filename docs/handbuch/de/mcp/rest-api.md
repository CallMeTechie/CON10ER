---
title: REST-API und OpenAPI
summary: Alles, was die Oberfläche kann, geht auch über die REST-API unter /api/v1. Die Beschreibung liegt als OpenAPI-Datei im Repository.
order: 30
related: [zugriff/dienstkonten-und-tokens, mcp/einrichten]
keywords: [api, rest, rest-api, openapi, /api/v1, automatisierung, skript, curl, token]
updated: 0.2.0
---

Die Weboberfläche von CON10ER nutzt selbst die REST-API unter `/api/v1`. Du kannst sie genauso aus Skripten und eigenen Agenten ansprechen.

## Anmelden {#anmelden}

Lege ein Dienstkonto mit passender Rolle und ein Token an, siehe [Dienstkonten und API-Tokens](hb:zugriff/dienstkonten-und-tokens). Schick das Token in jedem Aufruf mit:

```bash Terminal
curl -H "Authorization: Bearer c10t_…" https://con10er.example.com/api/v1/environments
```

## Die Beschreibung {#openapi}

Alle Endpunkte mit Parametern und Antworten stehen in der Datei `api/openapi.yaml` im Repository. Daraus kannst du Clients für deine Sprache erzeugen oder die Datei in Werkzeuge wie Swagger UI laden. [Zur OpenAPI-Datei](https://github.com/CallMeTechie/CON10ER/blob/main/api/openapi.yaml)

## Beispiele {#beispiele}

- `GET /api/v1/environments`: Hosts
- `GET /api/v1/environments/{envId}/containers`: Container eines Hosts
- `POST /api/v1/environments/{envId}/containers/{containerId}/actions/restart`: Container neu starten (Recht `container:restart`)
- `GET /api/v1/handbook/search?q=sftp`: im Handbuch suchen
- `GET /api/v1/system/info`: Version und Datenbank

## Regeln {#regeln}

- Jeder Aufruf prüft die Rechte des Tokens und steht bei Änderungen im Audit-Log.
- Tokens von Assistent-Dienstkonten unterliegen dem Not-Aus.
- Anfragen sind auf 4 MiB begrenzt.
