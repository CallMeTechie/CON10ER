---
title: Write changes back
summary: Write changes from the editor to the repository as a commit directly on the branch or as a pull or merge request.
order: 40
related: [git/stacks-aus-git, git/zugangsdaten#schreiben, stacks/grafischer-editor]
keywords: [write back, writeback, commit, pull request, merge request, branch, push, commit to repository]
updated: 0.2.0
---

If a stack comes from Git and you change it in CON10ER, for example in the graphical editor, you write the change back with **Commit to repository**. That way the repository stays the source.

## Two ways {#wege}

- **Commit directly to the branch:** quick when you work on the repository alone. Afterwards the stack counts as in sync.
- **New branch and pull request** (GitHub, Gitea, Forgejo) or **merge request** (GitLab): good in a team, because someone reviews. Optionally as a draft.

## How to do it {#ablauf}

1. Change the draft and click **Commit to repository**.
2. Check the comparison with the state in the repository.
3. Pick the way and enter a commit message. CON10ER suggests one.
4. Optional: **Deploy after the merge**. As soon as the merge arrives through a webhook or polling, CON10ER deploys.

CON10ER shows protected branches and missing write access beforehand. With SSH keys the branch is pushed and you open the request in the browser.

> [!NOTE]
> If the file in the repository changed since the last sync, CON10ER warns you. Only overwrite it if you are sure.
