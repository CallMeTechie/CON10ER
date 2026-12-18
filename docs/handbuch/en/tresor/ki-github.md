---
title: GitHub token for the assistant
summary: How to let the AI assistant and MCP clients work with GitHub safely – read repos and propose pull requests without them ever seeing the token.
order: 30
related: [tresor/ueberblick, zugriff/vier-augen, assistent/freigaben, mcp/werkzeuge]
open_in: /settings/tenant/tresor/neu
open_in_label: New entry
keywords: [github, token, fine-grained, personal access token, pull request, pr, branch, repository, ai, assistant, mcp, claude code, approval, main, c10/, github.repo.read, github.file.read, github.pull_request.create, github.pull_request.status]
updated: 0.5.0
---

With a GitHub token from the vault the assistant can read repositories and files and propose changes as a **pull request** – in the built-in chat and over MCP (e.g. Claude Code). The token stays on the server: CON10ER only inserts it when it calls GitHub. The assistant, MCP clients and the model provider never see it.

## What the assistant may do with it {#werkzeuge}

| Tool | What it does | Approval |
|---|---|---|
| `github.repo.read` | list the repositories the token sees; details and branches of a repository | no |
| `github.file.read` | read a text file (at most 1 MiB) | no |
| `github.pull_request.status` | state of a pull request and its checks | no |
| `github.pull_request.create` | create a branch, change files, open a pull request | yes |

Writes **never go directly to the default branch** (usually `main`): CON10ER always creates its own branch `c10/…`, commits there and opens a pull request. You merge it yourself on GitHub. If anyone tries to write directly to `main`, CON10ER blocks it and records it in the usage log as **blocked**.

## 1. Create the token on GitHub {#token}

Use a **fine-grained token** – it only works for the repositories and permissions you pick.

1. On GitHub open **Settings › Developer settings › Personal access tokens › Fine-grained tokens** and click **Generate new token**.
2. Enter a name, e.g. `CON10ER assistant`, and choose an **expiration** (e.g. 90 days).
3. Under **Resource owner** pick your account or your organisation.
4. Under **Repository access** choose **Only select repositories** and only the repositories the assistant should work on.
5. Under **Permissions › Repository permissions** set:
   - **Contents: Read and write** (read files and change them on the new branch),
   - **Pull requests: Read and write** (open and view pull requests),
   - **Metadata: Read-only** is set by GitHub automatically.
   Leave everything else at **No access**. If the assistant should only read, **Contents: Read-only** is enough.
6. Click **Generate token** and copy the token. GitHub shows it only once.

> [!TIPP]
> Also protect `main` on GitHub with a **branch protection rule** ("Require a pull request before merging"). Then nothing reaches `main` without a pull request from any side.

## 2. Put the token into the vault {#eintragen}

1. Open **Settings › Tenant › Vault** and click **New entry**. [Open in CON10ER: New entry](app:/settings/tenant/tresor/neu)
2. Choose the kind **Git access** (sign-in **HTTPS with token**) or **Token**.
3. Enter a name, e.g. `GitHub CallMeTechie (Token)`, and paste the token as the value. Enter GitHub's expiration date under **Expires on** so CON10ER reminds you in time.

## 3. Set the targets {#ziele}

Under **Allowed targets** enter `api.github.com` (and `github.com` if stacks also use the entry to fetch Git). The assistant and MCP may only send the token to these hosts. Without `api.github.com` CON10ER refuses every use by the GitHub tools.

## 4. Set the AI use {#ki}

1. Under **Use by AI** choose **Read only** (only the reading tools) or **Read and write** (pull requests too).
2. Under **Allowed for** choose whether the built-in assistant, MCP connections or both may use the entry.
3. Leave **Write actions need approval** switched on.
4. Click **Save entry**.

Afterwards the entry shows under **Used by › AI tools** what the assistant may do with it.

## 5. Approval {#freigabe}

A pull request only runs once a person approves it. CON10ER splits it into three steps: create the branch `c10/…` from the default branch, change the files there, open the pull request. The approval shows the repository, the branch, the change line by line and which vault entry CON10ER inserts.

- **In the chat** you approve yourself if you have the permissions (`git:manage` and `approval:decide`) – the assistant acts on your behalf. Afterwards the card shows the link to the pull request.
- **Over MCP** there is no card: the tool answers **approval requested** with the ID and the link to the request. A person decides in the **inbox** at the top right (or under **Approvals**); the MCP client checks the state with `get_approval` and after the run only gets the result – the link to the pull request.
- **Four eyes:** If you switch on the rule **AI write actions with vault access** under **Settings › Tenant › Approvals & four eyes**, a second person has to approve for entries with **Write actions need approval** – never the one who asked. See [Four-eyes approvals](hb:zugriff/vier-augen).

If a file on `main` changed since the plan was proposed, CON10ER stops instead of writing a change other than the approved one.

## Usage log {#protokoll}

Every use appears in the entry's **usage log** and in the audit log (`vault.entry.use`): who (AI assistant with the person, or the MCP client), what (e.g. "Pull Request #12 in con10er-shop angelegt"), where to, reading or writing, the result and who approved. CON10ER filters GitHub's answers, error messages included, before the assistant sees them – the token appears nowhere.

## GitHub Enterprise {#enterprise}

The GitHub tools call `https://api.github.com`. For GitHub Enterprise Server the administrator sets `CON10ER_GITHUB_API_URL` (e.g. `https://github.example.com/api/v3`); its host must then be in the entry's **Allowed targets**.
