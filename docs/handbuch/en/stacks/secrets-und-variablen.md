---
title: Secrets and variables
summary: Use passwords and keys safely in stacks – with encrypted secrets and the .env file.
order: 60
runtimes: [docker]
related: [stacks/stack-anlegen, zugriff/benutzer-und-rollen, betrieb/sicherung]
open_in: /stacks
open_in_label: Stacks
keywords: [secret, secrets, password, variable, env, .env, environment variable, encrypted]
updated: 0.2.0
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

## Who sees secrets {#rechte}

Only whoever has `stack:secrets.read` may show values. The AI assistant never gets secret values; known values are replaced by `[REDACTED]` in its output.

> [!WARNING]
> Secrets are encrypted with CON10ER's master key. If `secret.key` is lost, they can't be read any more. Back up the key separately, see [Back up CON10ER](hb:betrieb/sicherung).
