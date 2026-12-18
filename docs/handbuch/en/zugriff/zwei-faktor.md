---
title: Second factor and passkeys
summary: Protect accounts with an authenticator app or a passkey. Administrators can require the second factor for roles or all accounts.
order: 30
related: [erste-schritte/erste-anmeldung, zugriff/oidc-ldap, betrieb/haertung]
open_in: /account/security
open_in_label: Account security
keywords: [2fa, second factor, totp, authenticator, passkey, webauthn, security key, recovery codes, mfa]
updated: 0.4.3
---

A second factor protects your account even if someone knows your password.

## Authenticator app (TOTP) {#totp}

1. Open **Account security** in the menu with your name. [Open in CON10ER: Account security](app:/account/security)
2. Scan the QR code with an app such as Aegis, 2FAS or Google Authenticator.
3. Enter the six-digit code.
4. Save the ten **recovery codes**.

## Passkeys and security keys {#passkeys}

Passkeys (WebAuthn) work with a fingerprint, your face or a key such as a YubiKey. You can register several and also sign in with a passkey without any password.

> [!NOTE]
> Passkeys need a host name, not an IP address. They only work for that name. Set `CON10ER_PUBLIC_URL` before you register passkeys.

## Required for everyone {#pflicht}

- **Per role:** roles with “2FA required” lock everything except the account pages until a second factor is set up.
- **Server-wide:** under **Settings › Sign-in** you choose whether accounts with a password (`local`) or all personal accounts (`all`) need a second factor.

## Confirm sensitive actions {#step-up}

For especially sensitive actions, such as the host terminal, CON10ER asks for the second factor again if the last confirmation is more than five minutes old.
