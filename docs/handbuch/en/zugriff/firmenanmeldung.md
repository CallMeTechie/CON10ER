---
title: Company sign-in (SSO) in CON10ER Cloud
summary: Your team signs in to CON10ER Cloud through your own OpenID Connect provider – set it up, test it, get roles from groups and link existing accounts.
order: 45
related: [erste-schritte/cloud, zugriff/benutzer-und-rollen, zugriff/oidc-ldap]
open_in: /settings/tenant/sso
open_in_label: Company sign-in (SSO)
keywords: [cloud, sso, single sign-on, oidc, company account, short name, entra, google workspace, keycloak, authentik, redirect url, sign-in link]
questions: How does my team sign in with the company account?|Why can somebody not sign in with the company account?|Where do I find the short name for the company sign-in?
updated: 0.11.0
---

With the **Team** and **Business** plans of CON10ER Cloud you set up your own provider under **Settings › Tenant › Company sign-in (SSO)**, e.g. Entra ID, Google Workspace, Keycloak or Authentik. You need the rights to manage users and roles in the tenant. The provider only applies to your tenant.

If you run CON10ER yourself, see [Sign-in with OIDC and LDAP](hb:zugriff/oidc-ldap) instead.

## Setting it up {#einrichten}

1. Create an application at your provider: type “web” or “confidential client” with authorization code. If it already asks for a redirect URL here, use any https address for now.
2. In CON10ER, choose **Set up provider**, enter issuer URL, client ID and client secret, choose the role for new accounts and save.
3. Copy the **redirect URL** shown and enter it at the provider.
4. **Test connection** checks the configuration and the signing keys. Only a real sign-in checks the client secret and the redirect URL: open the direct link in a private window.

The provider must be reachable through `https` with a publicly valid certificate at a **public address**. CON10ER Cloud does not fetch private or internal addresses. Up to five providers are possible.

## Signing in {#anmelden}

- **Direct link:** `https://<server>/sso/<short name>` leads straight to your provider. With several active providers the first one applies; each also has a link of its own.
- **Sign-in page:** choose **Sign in with company account** and enter the short name.

CON10ER never shows which companies have set up a sign-in. An unknown short name and a company sign-in that is not set up therefore lead to the same message.

Accounts with a password still sign in with e-mail address and password. Accounts created at the first sign-in through your provider have no password and only sign in through it.

## New and existing accounts {#konten}

- With **Create accounts on first sign-in** an account is created in your tenant. It counts towards the users of your plan; if the plan is full, the sign-in is refused.
- The provider must send an e-mail address. CON10ER sends a confirmation link to it, even if the provider reports it as confirmed.
- **Existing accounts are never connected by e-mail address.** If somebody already has an account, CON10ER refuses the first sign-in. The audit log then has an entry with the **external ID**. Open **Users & roles**, choose **Linked identities** for the account, pick the provider and enter the external ID. First check that it really belongs to this person.
- An account with rights on the whole server cannot sign in through the company sign-in.

## Roles from groups {#gruppen}

With **Map groups** you translate groups of your provider into roles – for the whole tenant or one environment – and into local groups. They are synced on every sign-in. Only roles, environments and groups of your tenant are possible; there are no rights on the server.

## Changing plans and cancelling {#plan}

If the company sign-in is no longer part of your plan, the providers stay saved but sign nobody in. You can still delete them. They work again after an upgrade. Accounts created automatically have no password and cannot sign in during this time. If somebody needs access anyway, delete the account and invite the person again by e-mail.

If the workspace is read-only after you cancelled, existing accounts can still sign in, but no new ones are created.

> [!TIP]
> Keep at least one administrator account with a password and a second factor in case your provider fails.
