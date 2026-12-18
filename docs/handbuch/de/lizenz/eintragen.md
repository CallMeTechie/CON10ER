---
title: Lizenz eintragen, prüfen und Kulanz
summary: Schlüssel eintragen und ersetzen, Offline-Lizenzdatei, Online-Prüfung, 14 Tage Kulanz und was bei Ablauf passiert.
order: 20
related: [lizenz/editionen, betrieb/benachrichtigungen, assistent/freigaben]
keywords: [lizenzschlüssel, cntr, aktivieren, installations-id, offline, lizenzdatei, kulanz, ablauf, abgelaufen, ungültig, prüfung, umzug, entfernen, freigeben, activ8, jwks, öffentliche schlüssel, eol, end of life, ende der unterstützung]
open_in: /settings/server/license
open_in_label: Lizenz
updated: 0.4.0
questions: Was passiert, wenn der Server einen Tag offline ist? | Wie ziehe ich die Lizenz auf einen neuen Server um? | Was passiert, wenn meine Lizenz abläuft? | Was bedeutet das Ende der Unterstützung für meine Lifetime-Lizenz?
---

Die Lizenz trägst du unter **Einstellungen › Server › Lizenz** ein (Recht `settings:manage`). Jede Änderung steht im Audit-Log. [In CON10ER öffnen: Lizenz](app:/settings/server/license)

## Schlüssel eintragen {#eintragen}

1. Kopiere den Schlüssel (`CNTR-XXXX-XXXX-XXXX-XXXX`) aus der E-Mail oder dem Kundenkonto.
2. Füge ihn unter **Neuen Schlüssel eingeben** ein und klicke **Aktivieren**.
3. CON10ER fragt ACTIV.8, bindet die Lizenz an die **Installations-ID** dieser Installation und zeigt Edition, Laufzeit und Lizenzwerte.

Der Schlüssel wird verschlüsselt gespeichert und nur maskiert angezeigt (Karte **Aktueller Plan**). Trägst du einen anderen Schlüssel ein, wird der alte bei ACTIV.8 freigegeben. **Lizenz entfernen** gibt die Installation frei und löscht Schlüssel und Token, danach gilt Community.

Der KI-Assistent kann das ebenfalls vorbereiten (Werkzeug `license_set`). Den Schlüssel selbst tippst du in einem eigenen Schritt des Plans ein; er geht nie durch den Chat.

## Ohne Internet {#offline}

Hat der Server keinen Zugang zu ACTIV.8, spielst du die Lizenz unter **Einstellungen › Server › Lizenz › Server ohne Internet** als Datei ein. Die Dateien lädst du im Kundenbereich unter Lizenzen herunter.

1. Kopiere die **Installations-ID**.
2. **Öffentliche ACTIV.8-Schlüssel:** Ein Server, der ACTIV.8 nie erreicht hat, braucht sie, um die Signaturen zu prüfen. Lade die Schlüsseldatei (JWKS, JSON) aus dem Kundenbereich herunter und klicke daneben **Datei hochladen**. CON10ER nimmt nur Ed25519-Signaturschlüssel für EdDSA an; enthält die Datei einen anderen Schlüssel, wird sie ganz abgelehnt. Die Schlüssel ergänzen die gespeicherten. Eine neue Datei brauchst du nur, wenn ACTIV.8 seine Schlüssel wechselt.
3. **Offline-Lizenzdatei:** Erstelle im Kundenbereich mit der Installations-ID eine Lizenzdatei (`.license`) und lade sie hoch. Sie ist signiert und an diese Installations-ID gebunden; nach jeder Verlängerung oder jedem Planwechsel spielst du die neue Datei ein.

Offline-Lizenzen werden nicht online geprüft. Jeder Upload steht im Audit-Log (`license.import`, `license.keys_import`, `license.eol_import`).

## Online-Prüfung {#pruefung}

CON10ER prüft die Lizenz einmal am Tag bei ACTIV.8, zusätzlich vor Ablauf des zuletzt erhaltenen Tokens. Die Antwort ist ein signiertes Token, das CON10ER selbst prüft; nur daraus nimmt es die Lizenzwerte. **Jetzt online prüfen** fragt sofort nach.

Ist ACTIV.8 nicht erreichbar, ändert sich nichts: CON10ER arbeitet mit dem gespeicherten Token weiter und versucht es stündlich erneut. Ein Netzwerkfehler sperrt nie etwas.

## Ablauf und Kulanz {#ablauf}

- **Kulanz:** Bleibt die Online-Prüfung aus (Server offline, ACTIV.8 nicht erreichbar) oder endet die Laufzeit, bleiben alle Funktionen noch **14 Tage** nach der letzten erfolgreichen Prüfung nutzbar. Ein Banner zeigt, bis wann.
- **Nach der Kulanz** fällt CON10ER auf Community zurück: Pro- und Provider-Funktionen werden gesperrt, Container laufen weiter, keine Daten gehen verloren. Hosts über der Grenze bleiben nutzbar, nur neue lassen sich nicht hinzufügen. Eingerichtete OIDC- und LDAP-Anbieter bleiben erhalten, lassen sich aber nicht ändern; nur Administratoren können sich noch darüber anmelden.
- **Ungültig:** Meldet ACTIV.8 die Lizenz als ungültig (gesperrt, erstattet, alle Installationen belegt), gilt sofort Community. Sieh im Kundenkonto nach.
- Sobald wieder eine gültige Lizenz da ist, ist alles wie vorher.

## Ende der Unterstützung (EOL) {#eol}

Stellt der Hersteller die Unterstützung von CON10ER ein, veröffentlicht ACTIV.8 eine signierte **EOL-Datei**. Bis dahin gibt es keine; das ist der Normalfall.

- **Mit Internet** fragt CON10ER einmal am Tag nach, zusammen mit der Lizenzprüfung. Solange nichts angekündigt ist, ändert sich nichts.
- **Ohne Internet** lädst du die Datei aus dem Kundenbereich unter **Server ohne Internet › EOL-Datei** hoch.

CON10ER übernimmt die Datei nur, wenn ihre Signatur mit den öffentlichen Schlüsseln von ACTIV.8 stimmt und sie für CON10ER ausgestellt ist. Dann erscheint oben auf der Lizenzseite und für Administratoren auf jeder Seite der Hinweis **Ende der Unterstützung angekündigt** mit dem Text des Herstellers. **Lifetime-Lizenzen laufen danach ohne ACTIV.8 weiter:** Sie brauchen keine Online-Prüfung mehr und laufen nicht mehr ab, weil eine Prüfung fehlt. Abos sind davon nicht betroffen; sie enden wie vereinbart.

## Benachrichtigungen {#benachrichtigungen}

CON10ER meldet über deine [Benachrichtigungskanäle](hb:betrieb/benachrichtigungen), wenn die Lizenz in 14 und in 3 Tagen abläuft (`license.expiring`), die Kulanzzeit beginnt (`license.grace`), sie vorbei ist (`license.expired`) und wenn ACTIV.8 die Lizenz als ungültig meldet (`license.invalid`).

## Umzug auf einen neuen Server {#umzug}

Die Lizenz gilt für die Installations-ID. Für einen neuen Server gibst du sie zuerst frei: **Entfernen** auf dem alten Server oder die Installation im Kundenkonto freigeben. Dann trägst du den Schlüssel auf dem neuen Server ein. Stellst du eine Sicherung der Datenbank auf einem neuen Server wieder her, zieht die Installations-ID mit um.
