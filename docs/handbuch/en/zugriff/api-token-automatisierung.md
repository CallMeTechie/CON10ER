---
title: Create an API token for automation and store it safely on the server
summary: Step by step – create a token with the Server automation template, keep it in a protected file on the server, deploy with it, and later renew or revoke it.
order: 22
related: [zugriff/dienstkonten-und-tokens, mcp/rest-api, zugriff/audit-log, zugriff/mein-konto]
open_in: /settings/tokens
open_in_label: My API access
keywords: [api token, token, automation, script, cron, ci/cd, pipeline, server, curl, deploy, bearer, c10t, nano, chmod, revoke, renew, rotate, least privilege]
updated: 0.6.0
questions: How do I store an API token on my server? | How do I deploy a stack from a script?
---

This guide shows how a program on your server – a script, a CI/CD pipeline or a small helper – can use CON10ER safely. You don't need to know how to program, just a terminal on the server (e.g. via SSH).

## What is an API token? {#was}

An **API token** is a long, random password for programs. It always starts with `c10t_`. A program sends the token with every request and then acts on your behalf.

Use a token when something should run **without you**:

- a script that rolls out a stack again after an image update,
- a CI/CD pipeline that deploys after every Git push,
- a helper on the server that creates domains and routes.

Three rules keep tokens safe:

- **Allow only what is needed** (least privilege): a token for deploys doesn't need the right to manage users. If the token is stolen, the thief can only do what the token may do.
- **Set an expiry date**: a token valid for 90 days becomes worthless by then at the latest, even if you forget about it.
- **Revoke what you no longer need**: a revoked token stops working immediately.

> [!TIP]
> If the program runs permanently for the whole team, use a **service account** instead of your personal token. Then nothing depends on you as a person, and the audit log shows the program's name. See [Service accounts and API tokens](hb:zugriff/dienstkonten-und-tokens). Creating the token works the same way there.

## Create the token {#anlegen}

1. At the bottom of the sidebar, click the menu with your name and choose **Personal settings**.
2. On the left under **Personal**, choose **My API access**. [Open in CON10ER: My API access](app:/settings/tokens)
3. Click **Create token**.
4. **Name**: enter what the token is for, e.g. `server-automation-web01`. You will see this name in the audit log later.
5. **Validity**: keep **90 days**. Below the selection you see until when the token is valid.
6. Under **What should the token be allowed to do?** choose the template **Server automation (deploy + domains)**. It allows exactly four rights: see stacks (`stack:read`) and deploy them (`stack:deploy`), see domains (`proxy:read`) and manage them (`proxy:manage`).
7. At the bottom of the dialog, one line now says what the token may do and until when it is valid. If that's right, click **Create token**.

If you need something else, there are more templates: **Read only**, **Deploy stacks**, **Manage domains & routes** and **CI/CD with Git**. With **Custom selection** you pick the rights yourself. Templates with rights you don't have yourself are greyed out – a token can never do more than its owner.

> [!WARNING]
> After creating it, CON10ER shows the token **exactly once**. Only a hash is stored; it cannot be shown again later. Keep the window open until the token is on the server. If it gets lost, revoke it and create a new one.

## Store the token on the server {#ablegen}

The token goes into a file that only `root` can read. Log in to the server as `root` (or switch to root with `sudo -i`).

1. Open a new, empty file in the nano editor:

```bash Terminal
nano /root/.con10er-token
```

2. In CON10ER, click **Copy token** and paste the token into the terminal (usually with **Ctrl+Shift+V** or right-click › Paste). It must be on **one line** and start with `c10t_`.
3. Save: press **Ctrl+O**, then **Enter**.
4. Quit nano: press **Ctrl+X**.
5. Only root may read the file:

```bash Terminal
chmod 600 /root/.con10er-token
```

6. Check that the file really contains something:

```bash Terminal
wc -c /root/.con10er-token
```

The number at the front must **not be 0**. A token has 48 characters, so with the line ending `wc` shows `49`.

> [!NOTE]
> **Why not `echo c10t_… > /root/.con10er-token`?** Everything you type after `echo` is saved in the shell history (`~/.bash_history`). The token would then be there in plain text, even after you delete the file. With nano it only ends up in the file.

> [!NOTE]
> **Why `wc -c`?** Some ways of entering a secret show nothing while you type or paste (e.g. `read -s`). If pasting silently fails there, the file is empty and you only notice when the script fails. With nano you see the token, and `wc -c` confirms it.

## Test the token {#testen}

Ask CON10ER who you are. Replace `con10er.example.com` with the address you use to open CON10ER in the browser:

```bash Terminal
curl -H "Authorization: Bearer $(cat /root/.con10er-token)" https://con10er.example.com/api/v1/auth/me
```

If the answer contains your username, the token works. With `401` the token is wrong (empty file, cut off while pasting, expired or revoked). With `403` the token lacks a right.

After creating a token, the dialog already shows this command with the right address under **How to use it**, ready to copy.

## Deploy a stack {#deployen}

Every stack has an ID. You find it in the browser's address bar when you open the stack in CON10ER: it comes after `/stacks/`. This rolls it out again and pulls the latest images first:

```bash Terminal
curl -X POST \
  -H "Authorization: Bearer $(cat /root/.con10er-token)" \
  -H "Content-Type: application/json" \
  -d '{"pull":true}' \
  https://con10er.example.com/api/v1/stacks/STACK-ID/deploy
```

CON10ER answers right away with the operation (`"status":"running"` and an `id`) and deploys in the background. Whether it worked you see in CON10ER at the stack under its operations, or via the API at `GET /api/v1/stacks/STACK-ID/operations/OPERATION-ID` (`succeeded` or `failed`). Without `"pull":true` the existing images are used.

## Keep the token out of the process list {#prozessliste}

With `curl -H "Authorization: Bearer $(cat …)"` the shell puts the token into the command line. While curl runs, other users on the same server can see it with `ps`. If you are alone on the server, this is usually not a problem. Otherwise pass the header as configuration on standard input. `printf` is built into the shell and does not appear in the process list:

```bash Terminal
printf 'header = "Authorization: Bearer %s"\n' "$(cat /root/.con10er-token)" \
  | curl -K - https://con10er.example.com/api/v1/auth/me
```

For the deploy, add the other options as usual:

```bash Terminal
printf 'header = "Authorization: Bearer %s"\n' "$(cat /root/.con10er-token)" \
  | curl -K - -X POST -H "Content-Type: application/json" -d '{"pull":true}' \
    https://con10er.example.com/api/v1/stacks/STACK-ID/deploy
```

## Renew and revoke {#erneuern}

**Renew** before the token expires (or if you think someone might know it):

1. Under **My API access**, create a new token with the same template.
2. Open the file with `nano /root/.con10er-token`, delete the old line (**Ctrl+K**), paste the new token, save with **Ctrl+O**, **Enter** and quit with **Ctrl+X**.
3. Check with `wc -c` and the test above that it works.
4. Only then revoke the old token.

**Revoke**: under **My API access**, click **Revoke** in the token's row. Programs using it get `401` from then on. Afterwards delete the file too: `rm /root/.con10er-token`.

The list shows for each token when it was **last used** and when it **expires**. A token that hasn't been used for months can usually be revoked. Administrators see all tokens of the tenant under **Settings › Tenant › Users & roles › API tokens**.

## What the audit log shows {#audit}

You find the [audit log](hb:zugriff/audit-log) under **Settings › Tenant › Tenant audit log**. It contains:

- `token.create` and `token.revoke`: token created or revoked, with name, owner, the allowed rights and the expiry date in the details,
- every change a program makes with the token, e.g. `stack.deploy`. The **actor** is your name; the details (expand with the arrow on the left) show the **token's name** (`tokenName`).

With **Action starts with** `token.` you see only the token entries.

So give tokens meaningful names: then the audit log shows at once which script on which server did something.
