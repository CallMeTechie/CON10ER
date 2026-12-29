---
title: Erste Schritte in CON10ER Cloud
summary: Von der Einladung bis zur ersten App – Stacks in der CON10ER Cloud, eigene Hosts, Adressen, tägliche Sicherung, was dein Plan umfasst und was nach einer Kündigung passiert.
order: 50
related: [erste-schritte/erster-stack, hosts/agent, backups/komplettsicherung]
open_in: /
open_in_label: Dashboard
keywords: [cloud, con10er cloud, plan, limit, testphase, abo, kündigung, nur lesen, upgrade, einladung, manage.con10er.com, stacks, sicherung, zurücksetzen, adresse]
questions: Brauche ich einen eigenen Server?|Warum kann ich keinen weiteren Stack anlegen?|Wie setze ich einen Stack auf eine Sicherung zurück?|Was passiert nach der Kündigung mit meinen Daten?
updated: 0.14.1
---

In **CON10ER Cloud** laufen deine Apps bei uns. Du brauchst keinen eigenen Server: Du legst einen **Stack** an, und wir kümmern uns um Platz, Updates der Plattform und die tägliche Sicherung. Mit Team und Business kannst du zusätzlich [eigene Hosts](#server) verbinden.

## Anmelden {#anmelden}

Nach der Bestellung bekommst du eine E-Mail mit dem Link **Passwort festlegen** (7 Tage gültig). Danach meldest du dich mit deiner E-Mail-Adresse an. Der Kurzname deines Arbeitsbereichs, z. B. `acme`, ist nur eine Kennung – du brauchst ihn nur für die [Firmenanmeldung](hb:zugriff/firmenanmeldung). Richte unter **Einstellungen › Sicherheit** gleich einen zweiten Faktor ein.

## Erste App {#stack}

Ein **Stack** ist eine App mit allem, was dazugehört, zum Beispiel ein Blog mit seiner Datenbank.

1. Klicke auf der Startseite bei einer App auf **Starten**. **Alle Apps ansehen** zeigt den ganzen Katalog.
2. Prüfe die **Adresse**, zum Beispiel `fotos-acme.con10er.cloud`. Daneben steht, ob sie frei ist; ist sie vergeben, schlägt CON10ER eine andere vor. Mit **Eigene Domain …** nimmst du deine eigene.
3. Klicke auf **Jetzt starten**. HTTPS und tägliche Sicherung sind schon eingeschaltet.

4. Danach siehst du die **Übersicht** deines Stacks. Solange die App startet, steht dort **Startet noch …**. Sobald sie über ihre Adresse antwortet, erscheint der Knopf **App öffnen**. Die Compose-Datei öffnest du nur, wenn du willst: mit **Datei bearbeiten**.

Mehr musst du nicht einstellen. Passwörter erzeugt CON10ER selbst; Name, Zeitzone und Weiteres findest du unter **Weitere Einstellungen**.

Hast du eine eigene Compose-Datei, klicke auf **Compose-Datei einfügen** oder **Aus Git starten**. Manche Apps brauchen Zugriff auf den Host und laufen deshalb nicht in der CON10ER Cloud. CON10ER sagt dir das vor dem Start.

Eine **eigene Domain** kann CON10ER ablehnen, weil ein anderer Arbeitsbereich eine Domain darüber oder darunter benutzt. Melde dich dann beim Support: Wir geben sie dir frei, wenn sie dir gehört.

### Konto in der App einrichten {#ersteinrichtung}

Manche Apps fragen beim ersten Öffnen nach einem neuen Hauptkonto, zum Beispiel Gitea, WordPress, Uptime Kuma, Immich, n8n und Audiobookshelf. Andere starten mit einem Passwort, das jeder nachlesen kann, zum Beispiel BookStack, Joplin und Mealie. Wer die Adresse zuerst findet, könnte die App übernehmen. Deshalb liegt ihre Adresse **von Anfang an hinter der CON10ER-Anmeldung**.

1. Klicke auf der Startseite oder in der Übersicht des Stacks auf **App öffnen** und melde dich mit deinem CON10ER-Konto an.
2. Lege in der App dein Konto an oder ändere das Passwort. CON10ER zeigt dir den bekannten Zugang, wenn es einen gibt.
3. Entscheide dann in CON10ER:
   - **Einrichtung fertig, für alle öffnen**: Jeder erreicht die Adresse, und es gilt nur noch die Anmeldung der App. Apps auf dem Handy und andere Besucher kommen erst jetzt durch.
   - **Geschützt lassen**: Vor der App bleibt die CON10ER-Anmeldung. Öffnen kannst du die Adresse auch später noch.

Der Schutz bleibt bei einem Neustart, bei einer anderen Domain und nach einer Sperre. Löschst du die Daten eines Stacks oder setzt ihn auf eine Sicherung zurück, die älter als deine Einrichtung ist, schützt CON10ER die Adresse wieder. Öffnen darf nur, wer Domains ändern darf; es steht im Audit-Log.

> [!HINWEIS]
> CON10ER erkennt nur Apps aus dem Katalog. Startest du eine App mit einer eigenen Compose-Datei oder aus Git, schalte die Anmeldung unter **Domains › Routen-Login** selbst ein, bevor du sie einrichtest.

### Apps ohne eigene Anmeldung {#anmeldung-davor}

Node-RED, Prometheus, Loki, Homepage und Stirling-PDF fragen selbst nicht nach einem Passwort. CON10ER schaltet deshalb seine Anmeldung davor: Du öffnest die Adresse und meldest dich mit deinem CON10ER-Konto an, samt zweitem Faktor. Das können auch alle anderen Benutzer deines Arbeitsbereichs.

Soll jemand ohne CON10ER-Konto hinein, lege unter **Domains › Routen-Login** einen [Routen-Benutzer](hb:domains/routen-login#benutzer) mit eigenem Passwort an. Dort schaltest du die Anmeldung auch ab – dann ist die App für alle offen.

### Deine Stacks {#stackliste}

Unter **Stacks** siehst du Adresse, Status und letzte Sicherung. **Öffnen** führt zur App, das Menü **…** zum Zurücksetzen und Löschen. Darunter stehen dein Plan und die Sicherung.

Welche Apps nur auf eigenen Hosts laufen, steht unter [Apps in der CON10ER Cloud](hb:app-vorlagen/katalog#cloud).

### Was in der CON10ER Cloud anders ist {#unterschiede}

- **Adresse statt Port:** Freigegebene Ports (`ports:`) werden zu internen Ports. Von außen erreichst du deine App über ihre Domain.
- **Volumes statt Ordner:** Benannte Volumes funktionieren wie gewohnt, eigene Ordner auf dem Host gibt es nicht.
- **Fertige Images:** `build` geht nicht. Benutze ein Image aus einer Registry.
- **Kein Zugriff auf den Host:** `privileged`, Geräte, Host-Netz, der Docker-Socket und ähnliche Angaben sind gesperrt.

Enthält deine Compose-Datei etwas davon, nennt CON10ER vor dem Start alle Stellen auf einmal. Schwachstellen-Scans, eigene Backup-Richtlinien und die Host-Ansicht gibt es nur für eigene Hosts.

## Tägliche Sicherung {#sicherung}

Jede Nacht sichern wir die Volumes jedes Stacks und bewahren die Sicherungen **7 Tage** auf. Dabei hält CON10ER den Stack für einen Moment an, damit die Daten zusammenpassen. Klappt die Sicherung einmal länger nicht, bleibt die letzte erfolgreiche erhalten, solange es den Stack gibt.

Mit **Stack zurücksetzen …** wählst du einen Stack und eine Sicherung aus. CON10ER sichert zuerst den jetzigen Stand, spielt dann die Daten ein und startet den Stack wieder. Zurückgesetzt werden die Daten in den Volumes, nicht die Compose-Datei; dafür gibt es die Revisionen des Stacks. Ist gerade nicht genug Speicherplatz frei, sagt CON10ER dir das und ändert nichts. Versuch es dann später noch einmal.

Löschst du einen Stack, bleiben seine Sicherungen bis zum Ende der Aufbewahrung gespeichert, du kommst aber nicht mehr selbst heran. Lade vorher alles herunter, wenn du es noch brauchst.

**Alles herunterladen** erstellt eine [Komplettsicherung](hb:backups/komplettsicherung) mit allen Stacks und ihren Daten.

## Eigene Hosts verbinden {#server}

Mit **Team** und **Business** verbindest du beliebig viele eigene Hosts, zum Beispiel ein NAS im Büro. Stacks darauf zählen genauso wie Stacks in der CON10ER Cloud.

1. Öffne **Hosts › Host einbinden** und kopiere den Befehl. Für Podman oder als Compose-Datei wechselst du über dem Befehl.
2. Führe ihn auf einem Linux-Server mit Docker 24 oder neuer aus (x86_64 oder arm64).
3. Warte einen Moment: Der Host erscheint von selbst, meist nach 10 bis 20 Sekunden.

Der Agent baut die Verbindung **ausgehend** über Port 443 auf. Du musst keinen Port öffnen, und eine Firewall muss nur ausgehendes HTTPS erlauben. Das Token im Befehl gilt 24 Stunden und nur einmal; **Neuer Token** erzeugt einen neuen Befehl und macht den alten ungültig. Direkte Verbindungen über Docker-TCP, einen Socket oder die Kubernetes-API gibt es nicht.

Beim Starten einer App wählst du dann, ob sie in der CON10ER Cloud oder auf einem eigenen Host läuft. Deine eigenen Hosts sicherst du selbst mit [Backup-Richtlinien](hb:backups/richtlinien).

## Team einladen {#team}

Gib die E-Mail-Adresse und eine Rolle an. Die Person bekommt einen Link und legt ihr Passwort selbst fest. Eine Adresse kann in der CON10ER Cloud nur ein Konto haben.

## KI-Assistent {#assistent}

Der [KI-Assistent](hb:assistent/ueberblick) kennt die Regeln der CON10ER Cloud. Ist er eingerichtet, genügt ein Satz wie „Installiere Vikunja“: Er legt den Stack in der CON10ER Cloud an, die Adresse kommt von selbst, und er prüft, ob die App antwortet.

- Er arbeitet nur in deinem Arbeitsbereich und mit deinen Rechten.
- Für ihn gilt dein Plan. Sind alle Stacks belegt, sagt er es gleich und legt keinen Plan zur Freigabe an.
- Bevor er etwas löscht, fragt er dich, auch in der Stufe **Selbständig**.
- Werkzeuge für Hosts, Backup-Ziele, Swarm und Kubernetes hat er nur, wenn dein Plan eigene Hosts enthält.

## Dein Plan {#plan}

| Plan | Stacks | Benutzer | Dazu |
|---|---|---|---|
| **Start** | 3 | 3 | – |
| **Team** | 10 | 10 | eigene Hosts, Anmeldung über SSO, Vier-Augen-Freigaben, Alarme mit Eskalation |
| **Business** | 30 | unbegrenzt | alles aus Team, Export des Audit-Logs, bevorzugter Support |

- Jeder **Stack** zählt, auch ein angehaltener. Wie viele Container er hat, spielt keine Rolle.
- Eigene Hosts zählen nicht, nur die Stacks darauf.
- **Benutzer** sind Menschen; Dienstkonten zählen nicht mit.

Jeder Stack darf normal viel verbrauchen. Nur wenn einer dauerhaft an eine Obergrenze stößt, bekommst du einen Hinweis am Stack.

### Speicherplatz aufgebraucht {#speicherplatz}

Belegen deine Volumes und Images zu viel Platz, laufen deine Apps weiter, aber CON10ER lädt keine neuen Images und nimmt keine Deploys und neuen Stacks an. Lösch Daten, Volumes oder Stacks, die du nicht mehr brauchst. Beim Löschen eines Stacks bleiben seine Volumes, wenn du sie nicht mit auswählst. Nach ein paar Minuten geht es weiter.

In Team und Business richtest du die [Firmenanmeldung über SSO](hb:zugriff/firmenanmeldung) selbst ein.

Deinen Plan verwaltest du im Shop unter **Plan im Shop verwalten**.

## Wenn ein Limit erreicht ist {#limit}

Ein Limit schaltet nie etwas ab: Alles Vorhandene läuft weiter. Nur ein weiterer Stack oder ein weiteres Konto wird abgelehnt. CON10ER zeigt dann, was belegt ist und welcher Plan passt; **Auf Team wechseln** öffnet dein Abo. Der neue Plan gilt sofort.

Willst du nicht wechseln, lösche einen Stack oder ein Konto, das du nicht mehr brauchst.

## Zahlung offen und Sperre {#zahlung}

Ist eine Zahlung offen, erscheint oben auf jeder Seite ein Hinweis. Alles funktioniert weiter. Bleibt sie offen, wird der Arbeitsbereich **gesperrt**: Die Anmeldung und API-Token funktionieren nicht mehr, und deine Stacks in der CON10ER Cloud halten an. Ihre Daten bleiben. Sobald die Zahlung da ist, starten sie von selbst wieder. Container auf deinen eigenen Hosts laufen immer weiter.

## Nach der Kündigung {#kuendigung}

Nach dem Ende der Laufzeit **halten deine Stacks in der CON10ER Cloud an** und sind nicht mehr erreichbar; Besucher sehen eine neutrale Seite. Volumes und Sicherungen bleiben. Container auf deinen eigenen Hosts fasst CON10ER nicht an.

Der Arbeitsbereich ist dann **30 Tage nur lesbar**. Du kannst dich anmelden, alles ansehen, dein Passwort ändern und eine **Komplettsicherung** samt Daten aus den Volumes anlegen und herunterladen. Änderungen lehnt CON10ER ab. Oben auf jeder Seite stehen der Löschtag und **Alles herunterladen**.

Willst du bleiben, klicke in dieser Zeit im Kundenbereich des Shops auf **Wieder aktivieren**. Läuft dein Abo wieder, starten die Stacks, die CON10ER angehalten hat, nach kurzer Zeit von selbst. Was du vorher selbst gestoppt hattest, bleibt gestoppt.

Alle Administratoren und der Vertragspartner bekommen 7 Tage und 1 Tag vor der Löschung eine E-Mail. Am Löschtag entfernt CON10ER den Arbeitsbereich mit allen Daten: deine **Stacks in der CON10ER Cloud mit ihren Volumes und täglichen Sicherungen** und deine Komplettsicherungen, **auch die auf deinen Backup-Zielen**. Lade die Datei deshalb vorher herunter und bewahre sie an einem anderen Ort auf. Im Nur-lesen-Zustand kannst du unter **Backups** auch prüfen, ob sie lesbar ist. Die Snapshots deiner Backup-Richtlinien auf deinen eigenen Zielen bleiben, ebenso die Container auf deinen eigenen Hosts.

## Zu einer eigenen Installation wechseln {#wechsel}

Mit der [Komplettsicherung](hb:backups/komplettsicherung) ziehst du in beide Richtungen um: Datei herunterladen, in der anderen Installation einspielen und eigene Hosts neu verbinden. In Richtung CON10ER Cloud wählst du für die Stacks das Ziel **CON10ER Cloud**. Stacks und Benutzer aus der Datei zählen gegen deinen Plan. Was es in der CON10ER Cloud nicht gibt, lässt CON10ER aus und sagt es dir vorher. Daten aus Volumes kommen nur mit, wenn sie in der Datei stecken.
