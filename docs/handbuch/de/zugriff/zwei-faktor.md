---
title: Zweiter Faktor und Passkeys
summary: Schütze Konten mit einer Authenticator-App oder einem Passkey. Administratoren können den zweiten Faktor für Rollen oder alle Konten vorschreiben.
order: 30
related: [erste-schritte/erste-anmeldung, zugriff/oidc-ldap, betrieb/haertung]
open_in: /settings/security
open_in_label: Sicherheit
keywords: [2fa, zweiter faktor, totp, authenticator, passkey, webauthn, sicherheitsschlüssel, wiederherstellungscodes, mfa]
updated: 0.4.3
---

Ein zweiter Faktor schützt dein Konto, auch wenn jemand dein Passwort kennt.

## Authenticator-App (TOTP) {#totp}

1. Öffne **Einstellungen › Persönlich › Sicherheit**. [In CON10ER öffnen: Sicherheit](app:/settings/security)
2. Scanne den QR-Code mit einer App wie Aegis, 2FAS oder Google Authenticator.
3. Gib den sechsstelligen Code ein.
4. Speichere die zehn **Wiederherstellungscodes**.

## Passkeys und Sicherheitsschlüssel {#passkeys}

Passkeys (WebAuthn) funktionieren mit Fingerabdruck, Gesicht oder einem Schlüssel wie YubiKey. Du kannst mehrere registrieren und dich mit einem Passkey auch ganz ohne Passwort anmelden.

> [!HINWEIS]
> Passkeys brauchen einen Hostnamen, keine IP-Adresse. Sie gelten nur für diesen Namen. Setze `CON10ER_PUBLIC_URL`, bevor du Passkeys registrierst.

## Pflicht für alle {#pflicht}

- **Pro Rolle:** Rollen mit „2FA erforderlich“ sperren alles außer den Kontoseiten, bis ein zweiter Faktor eingerichtet ist.
- **Serverweit:** Unter **Einstellungen › Server › Anmeldung (SSO)** wählst du aus, ob Konten mit Passwort (`local`) oder alle Personenkonten (`all`) einen zweiten Faktor brauchen.

## Bestätigen für heikle Aktionen {#step-up}

Für besonders heikle Aktionen, etwa das Host-Terminal, fragt CON10ER den zweiten Faktor erneut ab, wenn die letzte Bestätigung länger als fünf Minuten her ist.
