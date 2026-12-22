---
title: Users and roles
summary: Who may do what? Roles bundle permissions, role bindings grant them for all hosts or single environments – to groups too.
order: 10
related: [zugriff/dienstkonten-und-tokens, zugriff/zwei-faktor, zugriff/oidc-ldap, zugriff/audit-log]
open_in: /settings/tenant/users
open_in_label: Users & roles
keywords: [users, roles, permissions, rbac, group, role binding, administrator, operator, deployer, viewer, auditor]
updated: 0.10.0
questions: Which role should my colleague get who only deploys? | How do I give someone access to just one host?
---

CON10ER controls access with **roles**. A role is a set of permissions such as `container:start` or `stack:deploy`. Every user has a role; with **role bindings** you grant additional roles for all hosts or just for certain environments.

## The built-in roles {#rollen}

| Role | May |
|---|---|
| Administrator | everything, including users, roles and settings (without host terminal) |
| Operator | run hosts, containers, stacks, jobs, backups and files, decide approvals; no user management |
| Deployer | edit and deploy stacks, connect Git, otherwise read only; no terminal |
| Viewer | read only, no secrets |
| Auditor | read plus audit log and terminal recordings |
| Assistant | like Operator, but without terminal, files, secret values, Git, job and backup management; for AI assistants |

You can extend the roles or create your own. **Settings › Tenant › Users & roles › Roles** lists all permissions.

## Create users {#benutzer}

The **e-mail address is the login name**. There is no separate username any more.

1. Open **Settings › Tenant › Users & roles › Users** and choose **Create user**. [Open in CON10ER: Users](app:/settings/tenant/users?tab=users)
2. Enter the **e-mail address**, the **display name**, if offered the **tenant**, and the **role**. The role applies like a binding for all hosts. Every address belongs to exactly one account on the server; case does not matter.
3. Choose how the person gets a password:
   - **Send an invitation by e-mail** (recommended): the person sets the password through a link. The link is valid for **7 days** and works once; the click also confirms the address. System e-mail must be set up.
   - **Set the password now**: for accounts without a mailbox or without system e-mail. With **change at first sign-in** the person has to set an own password before anything else.

Clicking a name opens the profile with roles, groups and four-eyes settings. Accounts from OIDC or LDAP are created by CON10ER at the first sign-in.

## The user list {#liste}

The column **E-mail address · sign-in** shows how each account signs in:

| Shown | Meaning |
|---|---|
| confirmed | signs in with this address |
| Invitation open · n days left | no password yet; send the invitation again from the ⋯ menu |
| Invitation expired | the link no longer works; **Send invitation again** |
| E-mail missing | signs in with the old username until an address is added |
| shared | several accounts have the same address; all sign in with their username until you change the address of one |

A bar above the list names the accounts that cannot sign in with e-mail yet; **Show only these** filters for them.

## Switch to sign-in with e-mail (0.10.0) {#umstellung}

After the update to 0.10.0:

- Accounts with a **unique address** sign in with the e-mail address at once. The old username still works in the same field for **90 days** after the update, afterwards only the address.
- Accounts **without an address** keep signing in with the username, without a deadline, until an address is added – by an admin or by the person under **Profile & e-mail**.
- With the **same address on several accounts** CON10ER merges nothing and picks no account. All keep signing in with the username until an admin changes an address.
- **OIDC/LDAP**, **passkeys** and the **second factor** stay unchanged.

Platform administrators see a one-time notice after the update with these numbers and the accounts concerned; addresses can be added right there.

## Only for certain hosts {#umgebung}

If someone should only work on one host, give them the **Viewer** role globally and create a binding under **Settings › Tenant › Users & roles › Role bindings**: user or group, role **Operator**, environment `web-01`. [Open in CON10ER: Access](app:/settings/tenant/users?tab=bindings)

## Groups {#gruppen}

Under **Settings › Tenant › Users & roles › Groups** you group users and bind roles to the whole group. With OIDC or LDAP groups can be filled automatically on every sign-in.

Nobody grants more than they have themselves: with `user:manage` you only manage accounts, roles and groups whose permissions you all hold too. This applies to roles, groups, invitations, passwords, e-mail addresses and API tokens. Otherwise CON10ER tells you that you cannot grant permissions you do not have.

> [!TIP]
> Grant as little as possible. Work with an operator account day to day yourself and use the administrator account only for administration.
