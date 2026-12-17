---
title: Route login
summary: Protect a route of CON10ER Edge against access – with own route users or the sign-in through CON10ER including 2FA, OIDC and groups.
order: 42
related: [domains/edge, domains/eingang, zugriff/zwei-faktor]
open_in: /domains/route-login
open_in_label: Domains › Route login
keywords: [route login, login, basic auth, route users, sign-in, sso, oidc, 2fa, groups, password, valid until]
updated: 0.4.0
questions: How do I protect a route with a password? | Can an outsider without a CON10ER account get in? | How do I require 2FA for a route?
---

With the route login CON10ER Edge protects a route. Per route you choose under **Domains › Route login**:

| Kind | For whom? |
|---|---|
| **No login** | The route is public. |
| **Route users** | Own users of the tenant only for routes, with a password – good for outsiders without a CON10ER account and for devices such as scanners. |
| **Sign-in through CON10ER** | The same accounts as in CON10ER, with 2FA, OIDC and groups. |

With GateControl as the entrance its route login applies; the switch "route login" of a route is passed on there.

## Route users {#benutzer}

Under **Route users** you add users with a password (at least 12 characters), a note, routes and optionally an expiry date. They have no access to CON10ER. Passwords are stored hashed with Argon2id. Browsers see a small sign-in page, scripts and devices sign in with HTTP Basic Auth. Disabled or expired users are locked out within 30 seconds. Path routes without a route login of their own (such as `/api`) take over the login of the route without path and with it its route users – until you assign route users to the path route itself; from then on only those get in.

## Sign-in through CON10ER {#con10er}

Without a session Edge redirects to the sign-in of CON10ER (local, OIDC, with 2FA). Afterwards the browser gets a route cookie for exactly this domain; the session lasts 12 hours by default (Domains › Entrance › Change). Optionally you limit the route to **groups** of the tenant and require a **second factor** (TOTP or passkey). Platform administrators may enter every route; other users only routes of their tenant. The sign-in through CON10ER needs a public address of CON10ER (`CON10ER_PUBLIC_URL`).

## IP allow list and rate limit {#weitere}

In the same dialog you set the IP allow list (addresses or networks) and an own rate limit of the route. Empty keeps the default of the entrance.
