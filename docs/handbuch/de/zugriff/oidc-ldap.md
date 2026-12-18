---
title: Anmeldung mit OIDC und LDAP
summary: Single Sign-on mit Keycloak, Authentik, Entra ID und anderen OIDC-Anbietern oder Anmeldung gegen LDAP und Active Directory, mit Gruppen-Zuordnung zu Rollen.
order: 40
related: [zugriff/benutzer-und-rollen, zugriff/zwei-faktor]
open_in: /settings/server/login
open_in_label: Anmeldung (SSO)
keywords: [oidc, openid connect, sso, single sign-on, keycloak, authentik, entra, ldap, active directory, gruppen, claims]
updated: 0.2.0
---

Statt eigener Passwörter können sich Benutzer über einen zentralen Anbieter anmelden. Eingerichtet wird das unter **Einstellungen › Server › Anmeldung (SSO)**.

## OpenID Connect {#oidc}

1. Lege beim Anbieter einen Client an und trag als Redirect-URL die Adresse ein, die CON10ER dir anzeigt (`…/api/v1/auth/oidc/<id>/callback`).
2. Trag in CON10ER Issuer-URL, Client-ID und Client-Secret ein.
3. Optional: Erlaube die Anmeldung nur Mitgliedern bestimmter Gruppen.
4. Teste die Verbindung und speichere.

Benutzername, E-Mail, Anzeigename und Gruppen kommen aus den Claims, standardmäßig `preferred_username`, `email`, `name` und `groups`.

## LDAP und Active Directory {#ldap}

Trag die Server-Adresse (`ldaps://` oder `ldap://` mit StartTLS), das Dienstkonto für die Suche und die Filter ein. Der Knopf **Active-Directory-Vorgaben** füllt Filter und Attribute für AD aus. Auf der Anmeldeseite wählen Benutzer dann das Verzeichnis.

## Konten und Gruppen {#gruppen}

- Mit „Konten bei der ersten Anmeldung anlegen“ entsteht ein Konto mit der gewählten Standardrolle.
- **Gruppenzuordnung:** Regeln übersetzen Gruppen des Anbieters in Rollen (global oder für eine Umgebung) und lokale Gruppen. Bei jeder Anmeldung wird abgeglichen.
- Konten werden nie über die E-Mail-Adresse verknüpft, sondern über Anbieter und feste ID.

> [!TIPP]
> Behalte immer ein lokales Administratorkonto mit zweitem Faktor als Notfallzugang, falls der Anbieter ausfällt.
