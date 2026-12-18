---
title: Sign-in with OIDC and LDAP
summary: Single sign-on with Keycloak, Authentik, Entra ID and other OIDC providers or sign-in against LDAP and Active Directory, with group mapping to roles.
order: 40
related: [zugriff/benutzer-und-rollen, zugriff/zwei-faktor]
open_in: /settings/server/login
open_in_label: Sign-in (SSO)
keywords: [oidc, openid connect, sso, single sign-on, keycloak, authentik, entra, ldap, active directory, groups, claims]
updated: 0.2.0
---

Instead of own passwords, users can sign in through a central provider. You set it up under **Settings › Server › Sign-in (SSO)**.

## OpenID Connect {#oidc}

1. At the provider, create a client and enter the redirect URL CON10ER shows you (`…/api/v1/auth/oidc/<id>/callback`).
2. Enter issuer URL, client ID and client secret in CON10ER.
3. Optional: allow sign-in only for members of certain groups.
4. Test the connection and save.

User name, e-mail, display name and groups come from the claims, by default `preferred_username`, `email`, `name` and `groups`.

## LDAP and Active Directory {#ldap}

Enter the server address (`ldaps://` or `ldap://` with StartTLS), the service account for searching and the filters. The **Active Directory defaults** button fills in filters and attributes for AD. On the sign-in page users then pick the directory.

## Accounts and groups {#gruppen}

- With “Create accounts on first sign-in” an account with the chosen default role is created.
- **Group mapping:** rules translate the provider's groups into roles (global or for an environment) and local groups. They are synced on every sign-in.
- Accounts are never linked by e-mail address, only by provider and a fixed ID.

> [!TIP]
> Always keep a local administrator account with a second factor as emergency access in case the provider fails.
