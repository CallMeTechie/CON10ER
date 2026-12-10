---
title: Webhooks
summary: Let GitHub, GitLab, Gitea or Forgejo report every push to CON10ER right away – signed and protected against replays.
order: 30
related: [git/stacks-aus-git, betrieb/reverse-proxy]
keywords: [webhook, push, github, gitlab, gitea, forgejo, secret, signature, hmac]
updated: 0.2.0
---

With a webhook CON10ER doesn't have to ask regularly: the Git host reports every push right away.

## Set up a webhook {#einrichten}

1. Open the stack, **Git** tab, and click **Generate secret** under **Webhook**.
2. Copy the **Webhook URL** and the **secret**. You see the secret only once.
3. At the Git host, create a webhook with content type JSON and enter the secret (see below).
4. Push a commit. The state lands in the draft, and with **Deploy automatically** on the host too.

- **GitHub, Gitea, Forgejo:** enter the secret as the signing key (“Secret”).
- **GitLab:** enter the secret as “Secret token”.

The URL has the form `<CON10ER_PUBLIC_URL>/hooks/git/<stack-id>`. The Git host must be able to reach it.

## What CON10ER checks {#pruefung}

- The signature of every delivery.
- The branch or tag: pushes to others are ignored.
- Replays: every delivery is accepted only once.

Your own scripts sign with `X-Con10er-Timestamp` and `X-Con10er-Signature: sha256=<HMAC>` over `<timestamp>.<body>`.

> [!TIP]
> If CON10ER only runs in your home network, GitHub can't reach the webhook. Use **Check periodically** then.
