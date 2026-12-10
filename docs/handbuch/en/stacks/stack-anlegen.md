---
title: Create a stack
summary: Create a new stack, write or paste the compose.yaml and save the draft before you deploy it.
order: 20
runtimes: [docker]
related: [stacks/was-ist-ein-stack, stacks/grafischer-editor, stacks/secrets-und-variablen, stacks/deploy-und-rollback]
open_in: /stacks
open_in_label: Stacks
keywords: [new stack, create, compose.yaml, draft, editor, convert docker run, template]
updated: 0.2.0
questions: How do I turn my docker run into a stack? | What do the hints of the check mean?
---

A stack starts as a **draft**. You can edit and save it at your own pace. CON10ER only starts containers when you deploy.

## Create a new stack {#anlegen}

1. Open **Stacks** and click **New stack**. [Open in CON10ER: Stacks](app:/stacks)
2. Enter a name. It becomes the Compose project name, so lowercase and without spaces.
3. Pick the host the stack should run on.
4. Click **Create stack**. The editor opens with the empty draft.

## Write the compose.yaml {#compose}

You write the file in the editor with syntax highlighting. CON10ER checks it while you type:

- **Errors** such as wrong indentation or unknown fields show up with their line number.
- **Hints** warn about risky options, for example `privileged: true` or a mounted Docker socket.

Ctrl+S saves the draft, **Format** indents the file neatly.

> [!TIP]
> You have a `docker run` command? Ask the AI assistant: “Turn this docker run into a compose.yaml”. It proposes the draft, you check it.

## Next to the compose.yaml {#dateien}

- **.env:** variables in the form `NAME=value` that Compose fills into the file.
- **Secrets:** passwords and keys, stored encrypted, see [Secrets and variables](hb:stacks/secrets-und-variablen).

## Existing Compose projects {#bestehend}

Containers that were started with `docker compose` before show up in CON10ER as unmanaged Compose projects. You see them and their containers. You can only edit and deploy stacks created in CON10ER.
