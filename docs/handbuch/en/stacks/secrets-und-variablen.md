---
title: Secrets and variables
summary: Use passwords and keys safely in stacks – with encrypted secrets and the .env file.
order: 60
runtimes: [docker]
related: [stacks/stack-anlegen, tresor/ueberblick, zugriff/benutzer-und-rollen, betrieb/sicherung]
open_in: /stacks
open_in_label: Stacks
keywords: [secret, secrets, password, variable, env, .env, environment variable, encrypted, missing, required, expected, interpolation]
updated: 0.5.0
---

Passwords don't belong in the `compose.yaml`. That's what every stack's **secrets** are for.

## Add a secret {#secret}

1. Open the stack and choose **Secrets**.
2. Click **Add secret**, enter a name and a value.
3. Use it in the Compose file as `${NAME}`.

```yaml compose.yaml
services:
  db:
    image: postgres:17
    environment:
      POSTGRES_PASSWORD: ${DB_PASSWORD}
```

Secrets are stored encrypted and only passed to Compose as environment variables on deploy, never written to the host as a file. A new value takes effect on the next deploy.

## Variables in the .env {#env}

Everything that isn't secret goes into the stack's `.env`, for example `TZ=Europe/Berlin`. If a variable is missing, the deploy dialog warns: “Not set, stays empty”.

## What the Compose file expects {#erwartet}

CON10ER reads which variables the `compose.yaml` uses and shows the state of each:

| Syntax | Without a value |
| --- | --- |
| `${NAME}`, `$NAME` | stays empty (warning) |
| `${NAME:-default}`, `${NAME-default}` | the default applies |
| `${NAME:?}`, `${NAME:?hint}` | **required:** Compose does not start, not even with an empty value |
| `${NAME?}` | **required:** Compose does not start; an empty value is allowed |
| `${NAME:+other}` | optional, nothing happens |

Missing variables appear in the **Secrets** or **.env** tab at the top, in the box **Expected by the Compose file**: the name is filled in, you only enter the value and click **Save all**. Secrets are stored encrypted, `.env` values are added at the end of the `.env` (an empty line `NAME=` is replaced), then the draft is saved. The tabs show the count, e.g. “Secrets 0 · 5 missing”. In the **Check** box on the right every missing name leads to its field; the green “All variables set” only appears when none is missing.

Whether a value should be a secret or a `.env` entry is suggested from its name; switch it per row with **As .env value** or **As secret**:

- **Secret** when a part of the name contains `SECRET`, `PASSWORD`, `PASSWD`, `TOKEN` or `CREDENTIAL`, or is `PASS`, `PWD`, `KEY`, `APIKEY`, `PRIVATE`, `SALT`, `PEPPER` or `DSN` (`STRIPE_WEBHOOK_SECRET`, `DB_PASSWORD`, `LICENSE_KEY`).
- **.env** when a part is `PUBLIC` or the last part only points to something: `FILE`, `PATH`, `DIR`, `NAME`, `USER`, `HOST`, `PORT`, `URL`, `ID` and the like (`PASSWORD_FILE`, `SSH_KEY_PATH`, `DB_USER`).
- **Identifiers of key pairs** (`…CLIENT_ID`, `…ACCESS_KEY_ID`, `…APP_ID`) only become a secret when the file also uses the secret half with the same prefix (`STRIPE_CLIENT_ID` with `STRIPE_CLIENT_SECRET`, `AWS_ACCESS_KEY_ID` with `AWS_SECRET_ACCESS_KEY`).

The AI assistant and MCP clients read the same list with the tool `stack_variables` (REST: `GET /api/v1/stacks/{id}/variables`): names, state, required and suggestion, never values.

## From the vault {#tresor}

A secret is either an **own value** for this stack only or a **reference to the vault**. For a reference choose **From the vault** under **Where does the value come from?**, search the entry and – for user + password, registry and Git entries – the **field** (user name or password). The value is put in on the server at deploy time and cannot be shown in the stack.

- When you renew the value in the vault, the **Secrets** tab shows “… has a new value” with **Restart now**, see [Renewing values](hb:tresor/erneuern#neustart).
- If an own value has the same content as a secret in another stack, it shows “Same value also in …”. **Move to vault** turns it into a vault entry; optionally all stacks with this value refer to it afterwards. CON10ER recognises this for values set from 0.5.0 on.
- Entries the AI may write with cannot be used. The allowed targets of an entry do not apply inside the container – only use entries meant for this stack.

Using a vault entry needs `stack:write` for the host and `vault:manage`.

## Who sees secrets {#rechte}

Only whoever has `stack:secrets.read` may show own values; CON10ER shows values from the vault to nobody. The AI assistant never gets secret values; known values are replaced by `[REDACTED]` in its output.

> [!WARNING]
> Secrets are encrypted with CON10ER's master key. If `secret.key` is lost, they can't be read any more. Back up the key separately, see [Back up CON10ER](hb:betrieb/sicherung).
