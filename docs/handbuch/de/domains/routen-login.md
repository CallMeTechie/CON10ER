---
title: Routen-Login
summary: Eine Route mit CON10ER Edge vor dem Zugriff schützen – mit eigenen Routen-Benutzern oder der Anmeldung über CON10ER inklusive 2FA, OIDC und Gruppen.
order: 42
related: [domains/edge, domains/eingang, zugriff/zwei-faktor]
open_in: /domains/route-login
open_in_label: Domains › Routen-Login
keywords: [routen-login, login, basic auth, routen-benutzer, anmeldung, sso, oidc, 2fa, gruppen, passwort, gültig bis]
updated: 0.4.0
questions: Wie schütze ich eine Route mit einem Passwort? | Kann ein Externer ohne CON10ER-Konto zugreifen? | Wie verlange ich 2FA für eine Route?
---

Mit dem Routen-Login schützt CON10ER Edge eine Route. Du wählst pro Route unter **Domains › Routen-Login**:

| Art | Für wen? |
|---|---|
| **Kein Login** | Die Route ist öffentlich. |
| **Routen-Benutzer** | Eigene Benutzer des Mandanten nur für Routen, mit Passwort – gut für Externe ohne CON10ER-Konto und für Geräte wie Scanner. |
| **Anmeldung über CON10ER** | Dieselben Konten wie in CON10ER, mit 2FA, OIDC und Gruppen. |

Bei GateControl als Eingang gilt der Routen-Login von GateControl; der Schalter „Routen-Login“ einer Route wird dort abgebildet.

## Routen-Benutzer {#benutzer}

Unter **Routen-Benutzer** legst du Benutzer mit Passwort (mindestens 12 Zeichen), Notiz, Routen und optional einem Ablaufdatum an. Sie haben keinen Zugang zu CON10ER. Passwörter werden mit Argon2id gehasht gespeichert. Browser zeigen eine kleine Login-Seite, Skripte und Geräte melden sich mit HTTP Basic Auth an. Gesperrte oder abgelaufene Benutzer kommen spätestens nach 30 Sekunden nicht mehr hinein. Pfad-Routen ohne eigenen Routen-Login (etwa `/api`) übernehmen den Login der Route ohne Pfad und damit auch deren Routen-Benutzer – bis du der Pfad-Route eigene Routen-Benutzer zuweist; dann kommen dort nur noch diese hinein.

## Anmeldung über CON10ER {#con10er}

Ohne Sitzung leitet Edge zur Anmeldung von CON10ER weiter (lokal, OIDC, mit 2FA). Danach bekommt der Browser ein Routen-Cookie für genau diese Domain; die Sitzung gilt standardmäßig 12 Stunden (Domains › Eingang › Ändern). Optional beschränkst du die Route auf **Gruppen** des Mandanten und verlangst einen **zweiten Faktor** (TOTP oder Passkey). Platform-Administratoren dürfen in jede Route; andere Benutzer nur in Routen ihres Mandanten. Die Anmeldung über CON10ER braucht eine öffentliche Adresse von CON10ER (`CON10ER_PUBLIC_URL`).

## IP-Freigabe und Rate-Limit {#weitere}

Im selben Dialog stellst du die IP-Freigabe (Adressen oder Netze) und ein eigenes Rate-Limit der Route ein. Leer bleibt der Standard des Eingangs, `-1` schaltet das Limit für die Route ab.

Das Rate-Limit zählt Anfragen pro Route und IP-Adresse. **Statische Dateien zählen nicht:** `GET`- und `HEAD`-Anfragen auf Pfade mit den Endungen `.js`, `.mjs`, `.css`, `.map`, `.woff`, `.woff2`, `.ttf`, `.otf`, `.png`, `.jpg`, `.jpeg`, `.gif`, `.webp`, `.avif`, `.svg`, `.ico` und `.webmanifest` sowie unter `/_app/immutable/`, `/assets/` und `/static/`. Eine Web-App, die beim ersten Aufruf Hunderte Skripte, Schriften und Symbole lädt, läuft so nicht ins Limit. Seiten, API-Aufrufe und alle anderen Methoden (`POST`, `PUT`, `DELETE` …) zählen immer. Wird das Limit überschritten, antwortet Edge mit 429 „Zu viele Anfragen“.
