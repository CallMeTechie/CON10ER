---
title: Deploy stacks from Git
summary: Connect a stack to a Git repository. CON10ER fetches the compose.yaml from there and deploys automatically if you like.
order: 10
runtimes: [docker]
related: [git/zugangsdaten, git/webhooks, git/zurueckschreiben, stacks/deploy-und-rollback]
open_in: /stacks
open_in_label: Stacks
keywords: [git, github, gitlab, gitea, forgejo, repository, gitops, fetch, auto-deploy, polling]
updated: 0.2.0
questions: How do I connect my stack to GitHub? | What happens to my local changes when fetching?
---

If your `compose.yaml` lives in a Git repository, CON10ER can fetch it from there. You get one source for all changes and see in the repository who changed what.

## Connect a stack {#verbinden}

1. Open the stack and choose the **Git** tab.
2. Enter the **Repository URL**: `https://…`, `ssh://…` or `git@host:path`.
3. Optional: **Branch or tag** (empty means default branch), **Compose file path** (default `compose.yaml`) and **.env file path**.
4. For private repositories choose a **Credential**, see [Credentials](hb:git/zugangsdaten).
5. Click **Connect**.

## Fetch and deploy {#abrufen}

- **Fetch now** gets the latest state into the draft. Nothing is deployed yet.
- **Fetch and deploy** gets the state and deploys it right away. The revision gets the comment `Git <commit>`.

> [!NOTE]
> If you changed the draft in the editor, a fetch doesn't simply overwrite it. CON10ER reports “local changes” and shows you the new state. You decide whether to discard or keep.

## Update automatically {#automatisch}

- **Check periodically:** CON10ER only asks for the branch's state at an interval of 60 seconds or more and only downloads on new commits.
- **Webhook:** the Git host reports pushes right away, see [Webhooks](hb:git/webhooks).
- **Deploy automatically:** new commits are deployed right away. Without this option they only land in the draft.

## Private networks {#private-netze}

Repositories in private networks (such as a Gitea in your home network) are blocked for protection. Allow them with `CON10ER_GIT_ALLOW_PRIVATE=true`.
The setting also covers the API of your Git provider (pull requests) and redirects. Metadata addresses of cloud providers always stay blocked.

## Limits {#grenzen}

CON10ER loads repositories of up to 100 MiB (packed, without older commits) and 256 MiB (unpacked). Larger ones do not fit: put the Compose files into a repository of their own. At most four fetches run at the same time, two per tenant; others wait for a moment.
