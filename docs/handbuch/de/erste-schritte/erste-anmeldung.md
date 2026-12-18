---
title: Erste Anmeldung
summary: Leg mit dem Setup-Token das erste Administratorkonto an, richte einen zweiten Faktor ein und lerne die Oberfläche kennen.
order: 30
related: [erste-schritte/installation, zugriff/zwei-faktor, zugriff/benutzer-und-rollen]
open_in: /account/security
open_in_label: Sicherheit des Kontos
keywords: [anmelden, login, setup, administrator, erstes konto, passwort]
updated: 0.4.3
---

Beim ersten Aufruf zeigt CON10ER die **Ersteinrichtung**. Hier legst du das erste Konto an. Es bekommt die Rolle Administrator und darf alles.

## Erstes Konto anlegen {#konto}

1. Kopiere das Setup-Token aus dem Log (`docker logs con10er 2>&1 | grep setup_token`).
2. Füge es auf der Seite **Ersteinrichtung** ein.
3. Wähle Benutzernamen, Anzeigenamen und ein langes Passwort.
4. Klicke auf **Konto anlegen**. Du bist danach angemeldet.

Das Token gilt nur, solange es noch kein Konto gibt. Bis dahin wird es bei jedem Start neu erzeugt und ins Log geschrieben. Mach CON10ER erst danach von außen erreichbar.

## Zweiten Faktor einrichten {#zweiter-faktor}

Als Administrator schützt du einen Root-Zugang. Richte deshalb gleich einen zweiten Faktor ein: eine Authenticator-App (TOTP) oder einen Passkey. [In CON10ER öffnen: Sicherheit](app:/account/security)

> [!TIPP]
> Speichere die zehn Wiederherstellungscodes an einem sicheren Ort, etwa in deinem Passwort-Manager. Mit ihnen kommst du rein, wenn das Handy weg ist.

## Die Oberfläche {#oberflaeche}

- Das **Dashboard** zeigt Hosts, laufende Container, Warnungen und die letzte Aktivität.
- Oben links wählst du die **Umgebung**: alle Hosts oder einen bestimmten.
- Die **Glocke** oben rechts zeigt Benachrichtigungen und offene Freigaben.
- Die Seitenleiste zeigt oben die Seiten der Umgebung, darunter Betrieb (Backups, Zeitpläne, Jobs, Freigaben, Benachrichtigungen …) und unter **Verwaltung** Zugriff, Audit-Log und die Einstellungen des Servers.
- Über das Menü mit deinem Namen unten in der Seitenleiste erreichst du **Mein Konto** und **Kontosicherheit**, wechselst die Sprache und meldest dich ab.

Weiter geht es mit [deinem ersten Stack](hb:erste-schritte/erster-stack).
