---
title: Benachrichtigungen per E-Mail
summary: Persönliche E-Mails zu Anträgen, Alarmen und Zertifikaten, Pflicht-Hinweise zur Sicherheit und der E-Mail-Versand, über den CON10ER sie sendet.
order: 17
related: [zugriff/mein-konto, betrieb/benachrichtigungen, zugriff/vier-augen]
open_in: /settings/profile
open_in_label: Profil & E-Mail
keywords: [benachrichtigung, e-mail, e-mail-versand, system-e-mail, smtp, alarm, vier-augen, zertifikat, sicherheitshinweis, e-mail an benutzer]
updated: 0.4.3
---

Neben den Kanälen für das ganze Team (siehe Benachrichtigungen) schickt CON10ER **persönliche E-Mails** – nur an **bestätigte Adressen**.

## Was du einstellen kannst {#auswahl}

Unter **Einstellungen › Persönlich › Meine Benachrichtigungen** schaltest du einzeln:

- **Vier-Augen-Anträge**, die du freigeben darfst,
- **Ergebnis deiner Anträge** (freigegeben, abgelehnt, ausgeführt, fehlgeschlagen),
- **Monitoring-Alarme** aus Kanälen „E-Mail an Benutzer“, in denen du eingetragen bist,
- **Zertifikate laufen ab** – wenn du Domains verwalten darfst.

**Sicherheitshinweise** lassen sich nicht abschalten: Anmeldung von einem unbekannten Gerät, zweiter Faktor geändert, API-Token angelegt, Passwort oder Adresse geändert.

## Kanal „E-Mail an Benutzer“ {#kanal}

Unter **Einstellungen › Mandant › Benachrichtigungen** legt ein Admin einen Kanal vom Typ **E-Mail an Benutzer** an und trägt E-Mail-Adressen ein (frühere Benutzernamen gehen weiter). Regeln und Alarmregeln nutzen ihn wie jeden anderen Kanal. Zugestellt wird an jede eingetragene Person mit bestätigter Adresse, die Alarme eingeschaltet hat; Personen anderer Mandanten werden übersprungen.

## E-Mail-Versand einrichten {#system-e-mail}

Alle diese Mails verschickt der Server über **einen SMTP-Zugang**, der für die ganze Installation gilt. Du richtest ihn unter **Einstellungen › Server › E-Mail-Versand** ein (Recht `settings:manage`): SMTP-Server, Verschlüsselung (TLS auf Port 465, STARTTLS auf Port 587 oder keine – nur zu einem SMTP-Server auf demselben Rechner), optional Port, Benutzername und Passwort, dazu der Absender (z. B. `CON10ER <hello@example.com>`) und optional eine Adresse für Antworten. Das Passwort wird verschlüsselt gespeichert und nie wieder angezeigt. [In CON10ER öffnen: E-Mail-Versand](app:/settings/server/mail)

Mit **Test an mich** schickst du dir eine Probe an die Adresse aus **Einstellungen › Persönlich › Profil & E-Mail**; scheitert die Zustellung, zeigt CON10ER die Antwort des SMTP-Servers. **Versand ausschalten** löscht den Zugang. Ohne E-Mail-Versand sind Bestätigungslinks, „Passwort vergessen“ und persönliche Mails aus, und die Oberfläche weist darauf hin.

E-Mail-Kanäle unter **Einstellungen › Mandant › Benachrichtigungen** können denselben Zugang nutzen: Mit **Server-E-Mail-Versand verwenden** trägst du dort nur noch die Empfänger ein. Freigeben dürfen das nur Server-Administratoren; Admins eines Mandanten tragen einen eigenen SMTP-Server ein.

> [!HINWEIS]
> Bis 0.4.2 wählte ein Admin dafür einen E-Mail-Kanal unter Benachrichtigungen aus. Beim Update übernimmt CON10ER SMTP-Server, Absender und Passwort dieses Kanals automatisch in den E-Mail-Versand; der Kanal selbst bleibt unverändert.
