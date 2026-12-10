---
title: REST API and OpenAPI
summary: Everything the interface can do also works over the REST API at /api/v1. The description lives as an OpenAPI file in the repository.
order: 30
related: [zugriff/dienstkonten-und-tokens, mcp/einrichten]
keywords: [api, rest, rest api, openapi, /api/v1, automation, script, curl, token]
updated: 0.2.0
---

CON10ER's web interface itself uses the REST API at `/api/v1`. You can call it the same way from scripts and your own agents.

## Sign in {#anmelden}

Create a service account with a suitable role and a token, see [Service accounts and API tokens](hb:zugriff/dienstkonten-und-tokens). Send the token with every call:

```bash Terminal
curl -H "Authorization: Bearer c10t_…" https://con10er.example.com/api/v1/environments
```

## The description {#openapi}

All endpoints with parameters and responses are in the file `api/openapi.yaml` in the repository. Generate clients for your language from it or load the file into tools like Swagger UI. [To the OpenAPI file](https://github.com/CallMeTechie/CON10ER/blob/main/api/openapi.yaml)

## Examples {#beispiele}

- `GET /api/v1/environments`: hosts
- `GET /api/v1/environments/{envId}/containers`: containers of a host
- `POST /api/v1/environments/{envId}/containers/{containerId}/actions/restart`: restart a container (permission `container:restart`)
- `GET /api/v1/handbook/search?q=sftp`: search the handbook
- `GET /api/v1/system/info`: version and database

## Rules {#regeln}

- Every call checks the token's permissions, and changes go into the audit log.
- Tokens of assistant service accounts are subject to the kill switch.
- Requests are limited to 4 MiB.
