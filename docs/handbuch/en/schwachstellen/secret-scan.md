---
title: Secret scan
summary: Finds plain-text passwords, tokens and private keys – in compose files, .env and image layers – without storing the values.
order: 61
runtimes: [docker]
related: [schwachstellen/scanner-module, tresor/ueberblick, stacks/secrets-und-variablen, schwachstellen/ausnahmen]
open_in: /scans?tab=secrets
open_in_label: Vulnerabilities › Secrets
keywords: [secret scan, secrets, plain-text password, token, private key, aws key, github token, .env, false alarm, move to vault]
updated: 0.9.0
questions: How do I find plain-text passwords? | Does CON10ER store the values it finds? | How do I move a password into the vault?
---

The **secret scan** looks for secrets in plain text. It is a [scanner module](hb:schwachstellen/scanner-module).

## What it checks {#was}

- **compose.yaml and .env of a stack:** variables whose name points to a secret (`PASSWORD`, `SECRET`, `TOKEN`, `API_KEY` …) and that hold a fixed value, plus well-known formats anywhere in the file: private keys, AWS and Google keys, tokens of GitHub, GitLab and Slack, Stripe live keys, passwords in addresses (`postgres://user:pass@…`). References like `${DB_PASSWORD}` or `…_FILE` do not count.
- **Image layers:** Trivy (the same pinned version as for the image scan) reads the files of all layers of the images of a stack or of a single image.

On every deploy the module checks the stack files of the content being deployed; what the policy does with it is described in [Scan policies](hb:schwachstellen/richtlinien#module).

## Values stay masked {#verdeckt}

CON10ER never stores a value it found, only **start, end and length** (`Som••••••••4!`, 12 characters). Exports and the assistant only see this form, too.

## Fixing {#beheben}

- **Move to vault:** For a finding in compose.yaml or .env CON10ER creates a stack secret with the value and replaces the line with `${NAME}`. The value does not leave the server. Only the draft is saved – deploy afterwards yourself. Change the value at the provider afterwards: it was in plain text, also in old revisions.
- **In an image:** stop copying the file into the image (e.g. `.dockerignore`), mount it as a secret at runtime, rebuild the image and renew the key.
- **False alarm:** a test key or sample value can be marked as a false alarm – with a reason and an end date, in the audit log.

## Limits {#grenzen}

- It finds what looks like a secret by name or format. A password in a variable with a neutral name is not found.
- Images must be on the host; missing images are named in the result.
