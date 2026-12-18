---
title: Users and roles
summary: Who may do what? Roles bundle permissions, role bindings grant them for all hosts or single environments – to groups too.
order: 10
related: [zugriff/dienstkonten-und-tokens, zugriff/zwei-faktor, zugriff/oidc-ldap, zugriff/audit-log]
open_in: /settings/tenant/users
open_in_label: Users & roles
keywords: [users, roles, permissions, rbac, group, role binding, administrator, operator, deployer, viewer, auditor]
updated: 0.4.3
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

1. Open **Settings › Tenant › Users & roles › Users** and create a user. [Open in CON10ER: Users](app:/settings/tenant/users?tab=users) Clicking a name opens the profile with roles, groups and four-eyes settings.
2. Choose the role. It applies like a binding for all hosts.
3. Give them a temporary password or let them sign in via OIDC/LDAP.

## Only for certain hosts {#umgebung}

If someone should only work on one host, give them the **Viewer** role globally and create a binding under **Settings › Tenant › Users & roles › Role bindings**: user or group, role **Operator**, environment `web-01`. [Open in CON10ER: Access](app:/settings/tenant/users?tab=bindings)

## Groups {#gruppen}

Under **Settings › Tenant › Users & roles › Groups** you group users and bind roles to the whole group. With OIDC or LDAP groups can be filled automatically on every sign-in.

> [!TIP]
> Grant as little as possible. Work with an operator account day to day yourself and use the administrator account only for administration.
