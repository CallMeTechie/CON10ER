---
title: Support-Anfragen
summary: Hilfe direkt in CON10ER anfragen – die Anfrage wandert Ebene für Ebene nach oben (Admins, Provider, Betreiber) und, wenn nötig, zum Hersteller. Jede Ebene sieht nur ihren Teil.
order: 95
related: [betrieb/fernsupport, mandanten/ansicht-uebernehmen, mandanten/provider, betrieb/benachrichtigungen]
open_in: /help/requests
open_in_label: Anfragen
keywords: [anfrage, support, ticket, hilfe, support-eingang, weitergeben, hersteller, eskalation, interne notiz, support-paket]
questions: Wie stelle ich eine Support-Anfrage?|Wer sieht meine Anfrage?|Wie gebe ich eine Anfrage an den Hersteller weiter?|Was sehen die anderen Ebenen von internen Notizen?
updated: 0.6.0
---

Wenn etwas nicht klappt, fragst du unter **Hilfe & Support › Anfragen**. Du musst nicht wissen, wer zuständig ist: Die Anfrage geht zuerst an deine Admins und von dort weiter, falls sie nicht helfen können.

## Anfrage stellen {#stellen}

1. Wähle, **worum es geht** (Zugriff & Rechte, Container & Stacks, Backups, Sonstiges), und gib einen **Betreff** ein.
2. Unter **Betrifft** kannst du den Stack, den Backup-Job oder anderes nennen – das hilft deinen Admins, die Stelle schnell zu finden.
3. Schreib deine **Nachricht**, wähle, **wie dringend** es ist, und hänge bei Bedarf Dateien an (je höchstens 10 MB).
4. **Was ich gerade sehe mitschicken** fügt die Seite, die du zuletzt offen hattest, die Version und die letzten Fehlermeldungen hinzu – ohne Passwörter.

Rechts steht unter **Wer hilft dir?**, wohin deine Anfrage geht. Antworten bekommst du in der Anfrage und im Eingang (Glocke); ob zusätzlich per E-Mail, stellst du unter **Einstellungen › Meine Benachrichtigungen › Support-Anfragen** ein.

## Wie Anfragen wandern {#ebenen}

Eine Anfrage geht Ebene für Ebene nach oben:

| Ebene | Wer | Wo |
|---|---|---|
| Benutzer | wer fragt | Hilfe & Support › Anfragen |
| Mandanten-Admin | die Admins des Mandanten | Hilfe & Support › Support-Eingang |
| Provider | die Admins des Providers (bei Unter-Mandanten) | Support-Eingang |
| Betreiber | die Betreiber des Servers | Support-Eingang |
| Hersteller | CON10ER auf con10er.com | nur über den Betreiber |

Ebenen, die es nicht gibt, fallen weg: Ein Mandant ohne Provider geht direkt zum Betreiber, Anfragen aus dem Mandanten „Standard“ gehen an den Betreiber. Ist der Provider zugleich Betreiber (z. B. NetHost betreibt den Server selbst), gibt es dafür nur eine Ebene. Fragt ein Admin selbst, geht seine Anfrage an die Ebene über ihm.

Im **Support-Eingang** sehen Admins die Anfragen, die ihre Ebene erreicht haben, eingefärbt nach Ebene: Mandant indigo, Provider lila, Server orange, beim Hersteller rot. Dort kannst du antworten, eine **interne Notiz** schreiben, mit **Ansicht übernehmen** nachsehen, was die Person sieht (der Grund ist mit der Anfragenummer vorausgefüllt), die Anfrage **an die nächste Ebene weitergeben** oder **zurück** an die Ebene darunter geben.

## Wer sieht was {#sichtbarkeit}

- **Antworten** an die Person, die gefragt hat, sehen alle Ebenen der Anfrage.
- Was du beim **Weitergeben** mitschreibst, sieht nur die Ebene, die die Anfrage bekommt, und die darüber. Die Ebenen darunter sehen nur „… hat die Anfrage weitergegeben“.
- **Interne Notizen** bleiben auf ihrer Ebene – weder nach unten noch nach oben sichtbar. Beim Weitergeben kannst du einzelne Notizen auswählen, die mitgehen.
- Antworten des Herstellers sieht zuerst nur der Betreiber; er entscheidet mit **An … weitergeben**, was nach unten geht.

## An den Hersteller weitergeben {#hersteller}

Nur der **Betreiber** (Lizenzinhaber) gibt an den Hersteller weiter, und nur mit einer bezahlten Lizenz (Pro, Provider, Betreiber). Unter **An Hersteller weitergeben** wählst du, was mitgeht:

- den **Verlauf** (interne Notizen nur einzeln ausgewählt),
- das **Support-Paket** dieses Servers (Protokolle, Status, Konfiguration ohne Geheimnisse; mit **Ansehen** vorher prüfen),
- ob die **Namen** der Beteiligten mitgehen – sonst werden sie ersetzt („Benutzer von Mandant A“),
- **Anhänge** (sie kommen ins Support-Paket),
- die **Priorität** und ob die Ebenen darunter erfahren, dass der Hersteller eingeschaltet ist.

Der Server schickt die Anfrage mit dem Lizenzschlüssel und der Installations-ID an con10er.com. Ist der Shop gerade nicht erreichbar, versucht er es später mit demselben Schlüssel erneut – es entsteht keine doppelte Anfrage. Danach steht die Anfrage auf **Beim Hersteller**. Antworten holt der Server jede Minute ab; sie erscheinen mit rotem Rand. Mit **Nachricht an CON10ER** reichst du Informationen nach.

Bittet der Hersteller um **Fernsupport**, erscheint in der Anfrage **Zugang freigeben**. Der Knopf öffnet **Hilfe & Support › Fernsupport** mit seinem Vorschlag (Dauer, Umfang, Mandant) – freigeben musst du selbst. Den Support-Code schickst du danach mit einem Klick in die Anfrage zurück. Ohne deine Freigabe kommt niemand hinein.

## Community und ohne Internet {#offline}

Mit der Community-Edition und auf Servern ohne Internet gibt es keine Weitergabe an den Hersteller. **An Hersteller weitergeben** zeigt dann die Support-Seite, die E-Mail-Adresse und **Support-Paket herunterladen** – das Paket kannst du dort anhängen.

## Aufbewahrung {#aufbewahrung}

Anfragen ohne Aktivität werden nach **2 Jahren** gelöscht, Anhänge nach **90 Tagen**, Support-Pakete nach **30 Tagen** (die Anfrage zeigt dann, dass die Datei gelöscht wurde). Anhänge und Support-Pakete liegen verschlüsselt auf dem Server. Jede Weitergabe, jede Notiz und jeder Download steht im Audit-Log.
