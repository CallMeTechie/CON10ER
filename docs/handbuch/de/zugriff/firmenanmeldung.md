---
title: Firmenanmeldung (SSO) in CON10ER Cloud
summary: Dein Team meldet sich in CON10ER Cloud über euren eigenen OpenID-Connect-Anbieter an – einrichten, testen, Rollen aus Gruppen und bestehende Konten verknüpfen.
order: 45
related: [erste-schritte/cloud, zugriff/benutzer-und-rollen, zugriff/oidc-ldap]
open_in: /settings/tenant/sso
open_in_label: Firmenanmeldung (SSO)
keywords: [cloud, sso, single sign-on, oidc, firmenkonto, kurzname, entra, google workspace, keycloak, authentik, redirect-url, anmeldelink]
questions: Wie meldet sich mein Team mit dem Firmenkonto an?|Warum kann sich jemand nicht über das Firmenkonto anmelden?|Wo finde ich den Kurznamen für die Firmenanmeldung?
updated: 0.11.0
---

Mit den Plänen **Team** und **Business** von CON10ER Cloud richtest du unter **Einstellungen › Mandant › Firmenanmeldung (SSO)** euren eigenen Anbieter ein, z. B. Entra ID, Google Workspace, Keycloak oder Authentik. Du brauchst dafür im Mandanten die Rechte, Benutzer und Rollen zu verwalten. Der Anbieter gilt nur für deinen Mandanten.

Betreibst du CON10ER selbst, gilt stattdessen [Anmeldung mit OIDC und LDAP](hb:zugriff/oidc-ldap).

## Einrichten {#einrichten}

1. Lege bei eurem Anbieter eine Anwendung an: Art „Web“ oder „vertraulicher Client“ mit Authorization Code. Verlangt er schon hier eine Redirect-URL, nimm vorerst eine beliebige https-Adresse.
2. Trag in CON10ER über **Anbieter einrichten** Issuer-URL, Client-ID und Client-Secret ein, wähle die Rolle für neue Konten und speichere.
3. Kopiere die angezeigte **Redirect-URL** und trag sie beim Anbieter ein.
4. **Verbindung testen** prüft Konfiguration und Signaturschlüssel. Client-Secret und Redirect-URL prüft erst eine echte Anmeldung: Öffne den direkten Link in einem privaten Fenster.

Der Anbieter muss über `https` mit einem öffentlich gültigen Zertifikat unter einer **öffentlichen Adresse** erreichbar sein. Private und interne Adressen ruft CON10ER Cloud nicht ab. Bis zu fünf Anbieter sind möglich.

## Anmelden {#anmelden}

- **Direkter Link:** `https://<server>/sso/<kurzname>` führt sofort zu eurem Anbieter. Bei mehreren aktiven Anbietern gilt der erste; jeder hat zusätzlich einen eigenen Link.
- **Anmeldeseite:** **Mit Firmenkonto anmelden** wählen und den Kurznamen eingeben.

CON10ER zeigt nirgends an, welche Firmen eine Anmeldung eingerichtet haben. Ein unbekannter Kurzname und eine nicht eingerichtete Firmenanmeldung führen deshalb zur selben Meldung.

Konten mit Passwort melden sich weiterhin mit E-Mail-Adresse und Passwort an. Konten, die bei der ersten Anmeldung über euren Anbieter entstanden sind, haben kein Passwort und melden sich nur über ihn an.

## Neue und bestehende Konten {#konten}

- Mit **Konten bei der ersten Anmeldung anlegen** entsteht ein Konto in deinem Mandanten. Es zählt zu den Benutzern deines Plans; ist der Plan voll, wird die Anmeldung abgelehnt.
- Der Anbieter muss eine E-Mail-Adresse übermitteln. CON10ER verschickt einen Bestätigungslink an sie, auch wenn der Anbieter sie als bestätigt meldet.
- **Bestehende Konten werden nie über die E-Mail-Adresse verbunden.** Hat jemand schon ein Konto, lehnt CON10ER die erste Anmeldung ab. Im Audit-Log steht dann der Eintrag mit der **externen ID**. Öffne **Benutzer & Rollen**, wähle beim Konto **Verknüpfte Identitäten**, den Anbieter und trag die externe ID ein. Vergleiche vorher, ob sie wirklich zu dieser Person gehört.
- Ein Konto mit Rechten auf dem ganzen Server kann sich nicht über die Firmenanmeldung anmelden.

## Rollen aus Gruppen {#gruppen}

Über **Gruppen zuordnen** übersetzt du Gruppen eures Anbieters in Rollen – für den ganzen Mandanten oder eine Umgebung – und in lokale Gruppen. Abgeglichen wird bei jeder Anmeldung. Möglich sind nur Rollen, Umgebungen und Gruppen deines Mandanten; Rechte auf dem Server gibt es nicht.

## Planwechsel und Kündigung {#plan}

Gehört die Firmenanmeldung nicht mehr zum Plan, bleiben die Anbieter gespeichert, melden aber niemanden an. Du kannst sie weiterhin löschen. Nach einem Upgrade funktionieren sie wieder. Automatisch angelegte Konten haben kein Passwort und können sich in dieser Zeit nicht anmelden. Braucht jemand trotzdem Zugang, lösche das Konto und lade die Person per E-Mail neu ein.

Ist der Arbeitsbereich nach einer Kündigung nur lesbar, können sich bestehende Konten weiter anmelden, neue entstehen nicht.

> [!TIPP]
> Behalte mindestens ein Administratorkonto mit Passwort und zweitem Faktor, falls euer Anbieter ausfällt.
