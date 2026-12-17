---
title: Benachrichtigungen per E-Mail
summary: Persönliche E-Mails zu Anträgen, Alarmen und Zertifikaten, Pflicht-Hinweise zur Sicherheit und die System-E-Mail, über die CON10ER sie sendet.
order: 17
related: [zugriff/mein-konto, betrieb/benachrichtigungen, zugriff/vier-augen]
open_in: /settings?tab=account
open_in_label: Mein Konto
keywords: [benachrichtigung, e-mail, system-e-mail, smtp, alarm, vier-augen, zertifikat, sicherheitshinweis, e-mail an benutzer]
updated: 0.4.2
---

Neben den Kanälen für das ganze Team (siehe Benachrichtigungen) schickt CON10ER **persönliche E-Mails** – nur an **bestätigte Adressen**.

## Was du einstellen kannst {#auswahl}

Unter **Mein Konto › Benachrichtigungen per E-Mail** schaltest du einzeln:

- **Vier-Augen-Anträge**, die du freigeben darfst,
- **Ergebnis deiner Anträge** (freigegeben, abgelehnt, ausgeführt, fehlgeschlagen),
- **Monitoring-Alarme** aus Kanälen „E-Mail an Benutzer“, in denen du eingetragen bist,
- **Zertifikate laufen ab** – wenn du Domains verwalten darfst.

**Sicherheitshinweise** lassen sich nicht abschalten: Anmeldung von einem unbekannten Gerät, zweiter Faktor geändert, API-Token angelegt, Passwort oder Adresse geändert.

## Kanal „E-Mail an Benutzer“ {#kanal}

Unter **Benachrichtigungen** legt ein Admin einen Kanal vom Typ **E-Mail an Benutzer** an und trägt Benutzernamen ein. Regeln und Alarmregeln nutzen ihn wie jeden anderen Kanal. Zugestellt wird an jede eingetragene Person mit bestätigter Adresse, die Alarme eingeschaltet hat; Personen anderer Mandanten werden übersprungen.

## System-E-Mail einrichten {#system-e-mail}

Alle diese Mails gehen über einen **E-Mail-Kanal (SMTP)**. Wähle ihn unter **Benachrichtigungen › System-E-Mail** (Recht `settings:manage`) und schick dir mit **Test an mich** eine Probe. Ohne System-E-Mail sind Bestätigungslinks, „Passwort vergessen“ und persönliche Mails aus, und die Oberfläche weist darauf hin.
