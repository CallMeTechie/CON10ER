---
title: Erste Anmeldung
summary: Leg mit dem Setup-Token das erste Administratorkonto an, richte einen zweiten Faktor ein und lerne die Oberfläche kennen.
order: 30
related: [erste-schritte/installation, zugriff/zwei-faktor, zugriff/benutzer-und-rollen]
open_in: /settings/security
open_in_label: Sicherheit
keywords: [anmelden, login, setup, administrator, erstes konto, passwort]
updated: 0.10.0
---

Beim ersten Aufruf zeigt CON10ER die **Ersteinrichtung**. Hier legst du das erste Konto an. Es bekommt die Rolle Administrator und darf alles.

## Erstes Konto anlegen {#konto}

1. Kopiere das Setup-Token aus dem Log (`docker logs con10er 2>&1 | grep setup_token`).
2. Füge es auf der Seite **Ersteinrichtung** ein.
3. Gib deine **E-Mail-Adresse** (sie ist dein Anmeldename), einen Anzeigenamen und ein langes Passwort ein.
4. Klicke auf **Konto anlegen**. Du bist danach angemeldet.

Das Token gilt nur, solange es noch kein Konto gibt. Bis dahin wird es bei jedem Start neu erzeugt und ins Log geschrieben. Mach CON10ER erst danach von außen erreichbar.

## Zweiten Faktor einrichten {#zweiter-faktor}

Als Administrator schützt du einen Root-Zugang. Richte deshalb gleich einen zweiten Faktor ein: eine Authenticator-App (TOTP) oder einen Passkey. [In CON10ER öffnen: Sicherheit](app:/settings/security)

> [!TIPP]
> Speichere die zehn Wiederherstellungscodes an einem sicheren Ort, etwa in deinem Passwort-Manager. Mit ihnen kommst du rein, wenn das Handy weg ist.

## Die Oberfläche {#oberflaeche}

- Das **Dashboard** zeigt Hosts, laufende Container, Warnungen und die letzte Aktivität.
- Oben links wählst du die **Umgebung**: alle Hosts oder einen bestimmten.
- Der **Eingang** oben rechts zeigt offene Freigaben, die auf dich warten, und Hinweise, etwa ablaufende Tresor-Einträge oder ein verfügbares Update.
- Die Seitenleiste zeigt nur die tägliche Arbeit: oben die Seiten der Umgebung, darunter Backups, Schwachstellen, Monitoring sowie Zeitpläne & Jobs. Ganz unten stehen **Einstellungen** und **Hilfe & Support** (Taste `?`).
- **Einstellungen** ist nach Ebenen geordnet: **Persönlich** (grün, nur dein Konto), **Mandant** (blau-violett, alle im Mandanten, etwa Benutzer & Rollen, Benachrichtigungen, Tresor, Audit-Log) und **Server** (orange, nur für Betreiber).
- Über das Menü mit deinem Namen unten in der Seitenleiste erreichst du die **Persönlichen Einstellungen**, wechselst die Sprache und meldest dich ab. Betreiber tragen dort das orange Abzeichen **Betreiber**.

Weiter geht es mit [deinem ersten Stack](hb:erste-schritte/erster-stack).
