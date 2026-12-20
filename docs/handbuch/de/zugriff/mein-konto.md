---
title: Persönliche Einstellungen
summary: Profil mit Anzeigename, E-Mail-Adresse, Sprache, Zeitzone und Profilbild, dazu Passwort, zweiter Faktor, API-Tokens und angemeldete Geräte an einem Ort.
order: 15
related: [zugriff/passwort-vergessen, zugriff/e-mail-benachrichtigungen, zugriff/zwei-faktor]
open_in: /settings/profile
open_in_label: Profil & E-Mail
keywords: [konto, profil, e-mail, adresse, sprache, zeitzone, profilbild, avatar, sitzungen, geräte, bestätigen]
updated: 0.10.0
---

Alles, was nur dich betrifft, liegt unter **Einstellungen › Persönlich** (grün markiert): **Profil & E-Mail**, **Sicherheit** (Passwort, zweiter Faktor, Passkeys), **Sitzungen**, **Meine Benachrichtigungen**, **Sprache & Darstellung** und **Meine API-Zugänge**. Du öffnest es über **Einstellungen** unten in der Seitenleiste oder über das Menü mit deinem Namen (**Persönliche Einstellungen**). Was für alle im Mandanten gilt, steht darunter unter **Mandant** (blau-violett), was den ganzen Server betrifft, unter **Server** (orange, nur für Betreiber).

## Profil {#profil}

**Anzeigename**, **Sprache** und **Zeitzone** gelten für dein Konto auf jedem Gerät: Die Sprache stellt CON10ER bei der Anmeldung ein, die Zeitzone nutzt es für Zeitangaben in der Oberfläche und in E-Mails. „Wie im Browser“ übernimmt die Einstellung des Browsers.

Das **Profilbild** ist ein PNG-, JPEG- oder WebP-Bild bis 256 KB. Der Server schneidet es quadratisch zu, verkleinert es auf 256 × 256 Pixel und speichert es neu – Metadaten wie Ort oder Kamera bleiben nicht erhalten. Ohne Bild zeigt CON10ER deine Initialen auf einer festen Farbe.

## E-Mail-Adresse und Anmeldung {#e-mail}

Deine E-Mail-Adresse ist zugleich dein **Anmeldename**. Du brauchst sie außerdem für „Passwort vergessen“, Sicherheitshinweise und Benachrichtigungen. Jede Adresse gehört auf diesem Server zu genau einem Konto.

1. Wähle **Adresse ändern**, gib die neue Adresse und dein aktuelles Passwort ein. Hast du einen zweiten Faktor eingerichtet, fragt CON10ER ihn ebenfalls ab.
2. An die neue Adresse geht ein **Bestätigungslink** (24 Stunden gültig, nur einmal nutzbar). Bis dahin zeigt die Seite **Wartet auf Bestätigung** mit **Link erneut senden** und **Änderung verwerfen**.
3. Bis du den Link öffnest, meldest du dich mit der **bisherigen Adresse** an. Danach gilt die neue, und deine anderen Sitzungen werden abgemeldet.

Die bisherige Adresse bekommt eine Nachricht mit dem Link **„Das war ich nicht“** (7 Tage gültig). Er verwirft die Änderung oder stellt die alte Adresse wieder her und meldet alle Sitzungen ab; ändere danach sofort dein Passwort.

Hattest du vor dem Update auf 0.10.0 einen Benutzernamen, funktioniert er noch 90 Tage im selben Feld; das Datum steht unter **Profil**. Ohne Adresse meldest du dich weiter mit dem Benutzernamen an, bis du eine einträgst.

Ist noch kein E-Mail-Versand eingerichtet, speichert CON10ER eine erste Adresse unbestätigt; bestätigen kannst du sie, sobald ein Administrator unter Einstellungen › Server › E-Mail-Versand den Versand einrichtet. Konten aus OIDC oder LDAP übernehmen die Adresse vom Anbieter (als bestätigt, wenn er sie bestätigt hat) und ändern sie dort.

## Sicherheit {#sicherheit}

Hier änderst du dein **Passwort** – alle anderen Sitzungen enden dabei. Der **zweite Faktor** und deine **API-Tokens** liegen unter Sicherheit; **Aktive Sitzungen** zeigt jedes angemeldete Gerät mit IP-Adresse, und du meldest fremde Geräte einzeln ab.

## Für Administratoren {#admins}

Unter **Einstellungen › Mandant › Benutzer & Rollen › Benutzer** siehst du die Adressen aller Konten und wie sie sich anmelden (siehe [Benutzer und Rollen](hb:zugriff/benutzer-und-rollen#liste)). Setzt du eine Adresse, bekommt die Person einen Bestätigungslink – außer du kreuzt **Adresse gilt als bestätigt** an, weil du sicher weißt, dass sie ihr gehört. Administratoren ohne Adresse sehen einen Hinweis, bis sie eine hinterlegen oder ihn ausblenden.

Der KI-Assistent liest nur das eigene Profil und sieht keine Adressen anderer Benutzer.
