---
title: Erste Schritte in CON10ER Cloud
summary: Von der Einladung bis zur ersten App – Server anbinden, Team einladen, was dein Plan umfasst und was bei einem erreichten Limit oder nach einer Kündigung passiert.
order: 50
related: [erste-schritte/erster-stack, hosts/agent, backups/komplettsicherung]
open_in: /
open_in_label: Dashboard
keywords: [cloud, con10er cloud, plan, limit, testphase, abo, kündigung, nur lesen, upgrade, einladung, manage.con10er.com]
questions: Wie binde ich meinen ersten Server an?|Warum kann ich keinen weiteren Host anbinden?|Was passiert nach der Kündigung mit meinen Daten?
updated: 0.11.0
---

In **CON10ER Cloud** betreiben wir den Server von CON10ER für dich. Deine Container laufen weiter auf **deinen eigenen Servern**; CON10ER Cloud speichert nur die Verwaltung: Stacks, Benutzer, Tresor, Zeitpläne und das Audit-Log.

## Anmelden {#anmelden}

Nach der Bestellung bekommst du eine E-Mail mit dem Link **Passwort festlegen** (7 Tage gültig). Danach meldest du dich mit deiner E-Mail-Adresse an. Der Kurzname deines Arbeitsbereichs, z. B. `acme`, ist nur eine Kennung – du brauchst ihn nur für die [Firmenanmeldung](hb:zugriff/firmenanmeldung). Richte unter **Einstellungen › Sicherheit** gleich einen zweiten Faktor ein.

## Ersten Server anbinden {#server}

Bei der ersten Anmeldung zeigt dir das Dashboard die **ersten Schritte** mit einem fertigen Befehl.

1. Öffne ein Terminal auf einem Linux-Server mit Docker 24 oder neuer (x86_64 oder arm64).
2. Kopiere den Befehl und führe ihn dort aus. Für Podman oder als Compose-Datei wechselst du über dem Befehl.
3. Warte einen Moment: Der Server erscheint von selbst, meist nach 10 bis 20 Sekunden.

Der Agent baut die Verbindung **ausgehend** über Port 443 auf. Du musst keinen Port öffnen, und eine Firewall muss nur ausgehendes HTTPS erlauben. Das Token im Befehl gilt 24 Stunden und nur einmal; **Neuer Token** erzeugt einen neuen Befehl und macht den alten ungültig.

Weitere Server bindest du unter **Hosts › Host hinzufügen** an, immer über den Agent. Direkte Verbindungen über Docker-TCP, einen Socket oder die Kubernetes-API gibt es in CON10ER Cloud nicht.

Mit **Zum Dashboard** verlässt du die ersten Schritte; der Knopf **Erste Schritte** auf dem Dashboard bringt dich zurück, bis alles erledigt ist.

## Team einladen {#team}

Gib die E-Mail-Adresse und eine Rolle an. Die Person bekommt einen Link und legt ihr Passwort selbst fest. Eine Adresse kann auf dem Server nur ein Konto haben.

## Dein Plan {#plan}

| Plan | Hosts | Benutzer | Dazu |
|---|---|---|---|
| **Start** | 3 | 3 | – |
| **Team** | 10 | 10 | Anmeldung über SSO, Vier-Augen-Freigaben, Alarme mit Eskalation |
| **Business** | 30 | unbegrenzt | alles aus Team, Export des Audit-Logs, bevorzugter Support |

- **Container** werden nicht gezählt.
- Ein **Host** zählt, sobald sich sein Agent angemeldet hat.
- **Benutzer** sind Menschen; Dienstkonten zählen nicht mit.

In Team und Business richtest du die [Firmenanmeldung über SSO](hb:zugriff/firmenanmeldung) selbst ein.

Deinen Plan verwaltest du im Shop unter **Plan im Shop verwalten**.

## Wenn ein Limit erreicht ist {#limit}

Ein Limit schaltet nie etwas ab: Alles Vorhandene läuft weiter. Nur ein weiterer Host oder ein weiteres Konto wird abgelehnt. CON10ER zeigt dann, was belegt ist und welcher Plan passt; **Im Shop upgraden** öffnet dein Abo. Der neue Plan gilt sofort. Hast du den Agent-Befehl schon ausgeführt und wurde er abgewiesen, funktioniert derselbe Befehl nach dem Upgrade, solange das Token gültig ist.

Willst du nicht wechseln, entferne einen Host oder ein Konto, das du nicht mehr brauchst.

## Zahlung offen und Sperre {#zahlung}

Ist eine Zahlung offen, erscheint oben auf jeder Seite ein Hinweis. Alles funktioniert weiter. Bleibt sie offen, wird der Arbeitsbereich **gesperrt**: Die Anmeldung und API-Token funktionieren nicht mehr. Deine Container laufen weiter.

## Nach der Kündigung {#kuendigung}

Nach dem Ende der Laufzeit ist der Arbeitsbereich **30 Tage nur lesbar**. Du kannst dich anmelden, alles ansehen, dein Passwort ändern und eine **Komplettsicherung** anlegen und herunterladen. Änderungen und Aufträge an deine Server lehnt CON10ER ab.

Alle Administratoren bekommen 7 Tage und 1 Tag vor der Löschung eine E-Mail. Am Löschtag entfernt CON10ER den Arbeitsbereich mit allen Daten und seinen Komplettsicherungen, **auch denen auf deinen Backup-Zielen**. Lade die Datei deshalb vorher herunter und bewahre sie an einem anderen Ort auf. Die Snapshots deiner Backup-Richtlinien auf deinen eigenen Zielen bleiben, ebenso deine Container.

## Zu einer eigenen Installation wechseln {#wechsel}

Mit der [Komplettsicherung](hb:backups/komplettsicherung) ziehst du in beide Richtungen um: Datei herunterladen, in der anderen Installation einspielen und die Agenten neu anbinden. Beim Einspielen in CON10ER Cloud zählen die Benutzer aus der Datei gegen deinen Plan.
