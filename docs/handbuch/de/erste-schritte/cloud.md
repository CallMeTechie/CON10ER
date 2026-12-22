---
title: Erste Schritte in CON10ER Cloud
summary: Von der Einladung bis zur ersten App – Stacks in der CON10ER Cloud, eigene Server, Adressen, tägliche Sicherung, was dein Plan umfasst und was nach einer Kündigung passiert.
order: 50
related: [erste-schritte/erster-stack, hosts/agent, backups/komplettsicherung]
open_in: /
open_in_label: Dashboard
keywords: [cloud, con10er cloud, plan, limit, testphase, abo, kündigung, nur lesen, upgrade, einladung, manage.con10er.com, stacks, sicherung, zurücksetzen, adresse]
questions: Brauche ich einen eigenen Server?|Warum kann ich keinen weiteren Stack anlegen?|Wie setze ich einen Stack auf eine Sicherung zurück?|Was passiert nach der Kündigung mit meinen Daten?
updated: 0.11.0
---

In **CON10ER Cloud** laufen deine Apps bei uns. Du brauchst keinen eigenen Server: Du legst einen **Stack** an, und wir kümmern uns um Platz, Updates der Plattform und die tägliche Sicherung. Mit Team und Business kannst du zusätzlich [eigene Server](#server) anbinden.

## Anmelden {#anmelden}

Nach der Bestellung bekommst du eine E-Mail mit dem Link **Passwort festlegen** (7 Tage gültig). Danach meldest du dich mit deiner E-Mail-Adresse an. Der Kurzname deines Arbeitsbereichs, z. B. `acme`, ist nur eine Kennung – du brauchst ihn nur für die [Firmenanmeldung](hb:zugriff/firmenanmeldung). Richte unter **Einstellungen › Sicherheit** gleich einen zweiten Faktor ein.

## Erste App {#stack}

Ein **Stack** ist eine App mit allem, was dazugehört, zum Beispiel ein Blog mit seiner Datenbank.

1. Wähle eine App aus dem Katalog oder lege einen Stack mit einer eigenen Compose-Datei an.
2. Nimm als Ziel **CON10ER Cloud**.
3. Deploye den Stack.

Deine App ist danach unter einer eigenen Adresse mit `https` erreichbar, zum Beispiel `blog-acme.con10er.cloud`. Eine eigene Domain richtest du am Stack unter **Domain** ein. Lehnt CON10ER sie ab, weil ein anderer Arbeitsbereich eine Domain darüber oder darunter benutzt, melde dich beim Support: Wir geben sie dir frei, wenn sie dir gehört.

Welche Apps nur auf eigenen Hosts laufen, steht unter [Apps in der CON10ER Cloud](hb:app-vorlagen/katalog#cloud).

### Was in der CON10ER Cloud anders ist {#unterschiede}

- **Adresse statt Port:** Freigegebene Ports (`ports:`) werden zu internen Ports. Von außen erreichst du deine App über ihre Domain.
- **Volumes statt Ordner:** Benannte Volumes funktionieren wie gewohnt, Ordner des Servers gibt es nicht.
- **Fertige Images:** `build` geht nicht. Benutze ein Image aus einer Registry.
- **Kein Zugriff auf den Server:** `privileged`, Geräte, Host-Netz, der Docker-Socket und ähnliche Angaben sind gesperrt.

Enthält deine Compose-Datei etwas davon, nennt CON10ER vor dem Start alle Stellen auf einmal. Schwachstellen-Scans, eigene Backup-Richtlinien und die Host-Ansicht gibt es nur für eigene Server.

## Tägliche Sicherung {#sicherung}

Jede Nacht sichern wir die Volumes jedes Stacks und bewahren die Sicherungen **7 Tage** auf. Dabei hält CON10ER den Stack für einen Moment an, damit die Daten zusammenpassen.

Beim **Zurücksetzen** wählst du eine Sicherung aus. CON10ER sichert zuerst den jetzigen Stand, spielt dann die Daten ein und startet den Stack wieder. Zurückgesetzt werden die Daten in den Volumes, nicht die Compose-Datei; dafür gibt es die Revisionen des Stacks.

Löschst du einen Stack, bleiben seine Sicherungen bis zum Ende der Aufbewahrung gespeichert, du kommst aber nicht mehr selbst heran. Lade vorher eine [Komplettsicherung](hb:backups/komplettsicherung) mit Daten herunter, wenn du sie noch brauchst.

## Eigene Server anbinden {#server}

Mit **Team** und **Business** bindest du beliebig viele eigene Server an. Stacks darauf zählen genauso wie Stacks in der CON10ER Cloud.

1. Öffne **Hosts › Host hinzufügen** und kopiere den Befehl. Für Podman oder als Compose-Datei wechselst du über dem Befehl.
2. Führe ihn auf einem Linux-Server mit Docker 24 oder neuer aus (x86_64 oder arm64).
3. Warte einen Moment: Der Server erscheint von selbst, meist nach 10 bis 20 Sekunden.

Der Agent baut die Verbindung **ausgehend** über Port 443 auf. Du musst keinen Port öffnen, und eine Firewall muss nur ausgehendes HTTPS erlauben. Das Token im Befehl gilt 24 Stunden und nur einmal; **Neuer Token** erzeugt einen neuen Befehl und macht den alten ungültig. Direkte Verbindungen über Docker-TCP, einen Socket oder die Kubernetes-API gibt es nicht.

Deine eigenen Server sicherst du selbst mit [Backup-Richtlinien](hb:backups/richtlinien).

## Team einladen {#team}

Gib die E-Mail-Adresse und eine Rolle an. Die Person bekommt einen Link und legt ihr Passwort selbst fest. Eine Adresse kann auf dem Server nur ein Konto haben.

## Dein Plan {#plan}

| Plan | Stacks | Benutzer | Dazu |
|---|---|---|---|
| **Start** | 3 | 3 | – |
| **Team** | 10 | 10 | eigene Server, Anmeldung über SSO, Vier-Augen-Freigaben, Alarme mit Eskalation |
| **Business** | 30 | unbegrenzt | alles aus Team, Export des Audit-Logs, bevorzugter Support |

- Jeder **Stack** zählt, auch ein angehaltener. Wie viele Container er hat, spielt keine Rolle.
- Eigene Server zählen nicht, nur die Stacks darauf.
- **Benutzer** sind Menschen; Dienstkonten zählen nicht mit.

Jeder Stack darf normal viel verbrauchen. Nur wenn einer dauerhaft an eine Obergrenze stößt, bekommst du einen Hinweis.

### Speicherplatz aufgebraucht {#speicherplatz}

Belegen deine Volumes und Images zu viel Platz, laufen deine Apps weiter, aber CON10ER lädt keine neuen Images und nimmt keine Deploys und neuen Stacks an. Lösch Daten, Volumes oder Stacks, die du nicht mehr brauchst. Beim Löschen eines Stacks bleiben seine Volumes, wenn du sie nicht mit auswählst. Nach ein paar Minuten geht es weiter.

In Team und Business richtest du die [Firmenanmeldung über SSO](hb:zugriff/firmenanmeldung) selbst ein.

Deinen Plan verwaltest du im Shop unter **Plan im Shop verwalten**.

## Wenn ein Limit erreicht ist {#limit}

Ein Limit schaltet nie etwas ab: Alles Vorhandene läuft weiter. Nur ein weiterer Stack oder ein weiteres Konto wird abgelehnt. CON10ER zeigt dann, was belegt ist und welcher Plan passt; **Im Shop upgraden** öffnet dein Abo. Der neue Plan gilt sofort.

Willst du nicht wechseln, lösche einen Stack oder ein Konto, das du nicht mehr brauchst.

## Zahlung offen und Sperre {#zahlung}

Ist eine Zahlung offen, erscheint oben auf jeder Seite ein Hinweis. Alles funktioniert weiter. Bleibt sie offen, wird der Arbeitsbereich **gesperrt**: Die Anmeldung und API-Token funktionieren nicht mehr, und deine Stacks in der CON10ER Cloud halten an. Ihre Daten bleiben. Sobald die Zahlung da ist, starten sie von selbst wieder. Container auf deinen eigenen Servern laufen immer weiter.

## Nach der Kündigung {#kuendigung}

Nach dem Ende der Laufzeit **halten deine Stacks in der CON10ER Cloud an** und sind nicht mehr erreichbar; Besucher sehen eine neutrale Seite. Volumes und Sicherungen bleiben. Container auf deinen eigenen Servern fasst CON10ER nicht an.

Der Arbeitsbereich ist dann **30 Tage nur lesbar**. Du kannst dich anmelden, alles ansehen, dein Passwort ändern und eine **Komplettsicherung** samt Daten aus den Volumes anlegen und herunterladen. Änderungen lehnt CON10ER ab.

Willst du bleiben, klicke in dieser Zeit im Kundenbereich des Shops auf **Wieder aktivieren**. Läuft dein Abo wieder, starten die Stacks, die CON10ER angehalten hat, nach kurzer Zeit von selbst. Was du vorher selbst gestoppt hattest, bleibt gestoppt.

Alle Administratoren bekommen 7 Tage und 1 Tag vor der Löschung eine E-Mail. Am Löschtag entfernt CON10ER den Arbeitsbereich mit allen Daten: deine **Stacks in der CON10ER Cloud mit ihren Volumes und täglichen Sicherungen** und deine Komplettsicherungen, **auch die auf deinen Backup-Zielen**. Lade die Datei deshalb vorher herunter und bewahre sie an einem anderen Ort auf. Die Snapshots deiner Backup-Richtlinien auf deinen eigenen Zielen bleiben, ebenso die Container auf deinen eigenen Servern.

## Zu einer eigenen Installation wechseln {#wechsel}

Mit der [Komplettsicherung](hb:backups/komplettsicherung) ziehst du in beide Richtungen um: Datei herunterladen, in der anderen Installation einspielen und eigene Server neu anbinden. In Richtung CON10ER Cloud wählst du für die Stacks das Ziel **CON10ER Cloud**. Stacks und Benutzer aus der Datei zählen gegen deinen Plan. Was es in der CON10ER Cloud nicht gibt, lässt CON10ER aus und sagt es dir vorher. Daten aus Volumes kommen nur mit, wenn sie in der Datei stecken.
