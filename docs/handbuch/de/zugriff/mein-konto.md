---
title: Mein Konto
summary: Profil mit Anzeigename, E-Mail-Adresse, Sprache, Zeitzone und Profilbild, dazu Passwort, zweiter Faktor, API-Tokens und angemeldete Geräte an einem Ort.
order: 15
related: [zugriff/passwort-vergessen, zugriff/e-mail-benachrichtigungen, zugriff/zwei-faktor]
open_in: /account
open_in_label: Mein Konto
keywords: [konto, profil, e-mail, adresse, sprache, zeitzone, profilbild, avatar, sitzungen, geräte, bestätigen]
updated: 0.4.3
---

Unter **Mein Konto** verwaltest du alles, was nur dich betrifft. Du öffnest es über das Menü mit deinem Namen unten in der Seitenleiste; dort stehen auch **Kontosicherheit**, **Passwort ändern** und **Sitzungen**. Was den Mandanten oder den ganzen Server betrifft, liegt nicht hier, sondern in der Seitenleiste (etwa **Zugriff** oder **Einstellungen**).

## Profil {#profil}

**Anzeigename**, **Sprache** und **Zeitzone** gelten für dein Konto auf jedem Gerät: Die Sprache stellt CON10ER bei der Anmeldung ein, die Zeitzone nutzt es für Zeitangaben in der Oberfläche und in E-Mails. „Wie im Browser“ übernimmt die Einstellung des Browsers.

Das **Profilbild** ist ein PNG-, JPEG- oder WebP-Bild bis 256 KB. Der Server schneidet es quadratisch zu, verkleinert es auf 256 × 256 Pixel und speichert es neu – Metadaten wie Ort oder Kamera bleiben nicht erhalten. Ohne Bild zeigt CON10ER deine Initialen auf einer festen Farbe.

## E-Mail-Adresse {#e-mail}

Die Adresse brauchst du für „Passwort vergessen“, Sicherheitshinweise und Benachrichtigungen. Jede Adresse gehört auf dieser Installation zu genau einem Konto.

1. Wähle **Adresse ändern**, gib die neue Adresse und dein aktuelles Passwort ein.
2. An die neue Adresse geht ein **Bestätigungslink** (24 Stunden gültig, nur einmal nutzbar). Die bisherige Adresse bekommt einen Hinweis.
3. Bis du den Link öffnest, gilt die **bisherige Adresse** weiter. Eine wartende Änderung kannst du zurücknehmen oder den Link erneut senden.

Ist noch kein E-Mail-Versand eingerichtet, speichert CON10ER eine erste Adresse unbestätigt; bestätigen kannst du sie, sobald ein Administrator unter Einstellungen › E-Mail-Versand den Versand einrichtet. Konten aus OIDC oder LDAP übernehmen die Adresse vom Anbieter (als bestätigt, wenn er sie bestätigt hat) und ändern sie dort.

## Sicherheit {#sicherheit}

Hier änderst du dein **Passwort** – alle anderen Sitzungen enden dabei. Der **zweite Faktor** und deine **API-Tokens** liegen unter Sicherheit; **Aktive Sitzungen** zeigt jedes angemeldete Gerät mit IP-Adresse, und du meldest fremde Geräte einzeln ab.

## Für Administratoren {#admins}

Unter **Zugriff › Benutzer** siehst du die Adressen aller Konten. Setzt du eine Adresse, bekommt die Person einen Bestätigungslink – außer du kreuzt **Adresse gilt als bestätigt** an, weil du sicher weißt, dass sie ihr gehört. Administratoren ohne Adresse sehen einen Hinweis, bis sie eine hinterlegen oder ihn ausblenden.

Der KI-Assistent liest nur das eigene Profil und sieht keine Adressen anderer Benutzer.
