---
title: Cloud-Kunden und Shop-Anbindung
summary: CON10ER Cloud auf deinem Server – wie du den Shop mit einem Klick verbindest, das Token erneuerst, Limits anpasst, Kunden sperrst und was bei der Löschung geschieht.
order: 110
related: [mandanten/ueberblick, mandanten/ansicht-uebernehmen, zugriff/audit-log, betrieb/konfiguration]
open_in: /settings/server/cloud
open_in_label: Cloud-Kunden
keywords: [cloud, cloud-kunden, shop, shop verbinden, CON10ER_CLOUD, CON10ER_CLOUD_TOKEN, "cloud:manage", limits, sperren, testphase, löschung, cloud-hosts, obergrenzen, app-domain, sicherung]
questions: Wie verbinde ich den Shop mit CON10ER?|Wie erneuere ich das Token des Shops ohne Ausfall?|Wie ändere ich das Limit eines Kunden?|Was wird bei der Löschung eines Kunden entfernt?
updated: 0.15.1
---

Mit **CON10ER Cloud** verkauft ein Shop Arbeitsbereiche auf deinem Server. Jeder Kunde ist ein eigener **Mandant**, den der Shop nach der Bestellung über die Cloud-Schnittstelle anlegt. Du siehst alle unter **Einstellungen › Server › Cloud-Kunden**.

## Einschalten {#einschalten}

Setze `CON10ER_CLOUD=on` in der `.env` neben `compose.yaml` und starte CON10ER dort mit `docker compose up -d` neu. Hast du CON10ER vor Version 0.15.1 installiert, führe vorher einmal das Installationsskript mit `--update` aus, denn ältere `compose.yaml` geben den Schalter nicht weiter. Ohne den Schalter fehlt die Seite, und die Schnittstelle antwortet mit 404. Außerdem brauchst du:

- den **E-Mail-Versand** (Einstellungen › Server › E-Mail-Versand) – ohne ihn gehen keine Einladungen hinaus, und Bestellungen werden abgelehnt,
- eine Lizenz, die genug **Mandanten** erlaubt,
- mindestens einen [Cloud-Host](#cloud-hosts), sonst können Kunden keine Stacks anlegen.

Schaltest du CON10ER Cloud später wieder aus, bleiben Limits und Sperren bestehender Kunden in Kraft. Nur die Schnittstelle, Erinnerungen und Löschungen ruhen.

## Cloud-Hosts {#cloud-hosts}

Die Stacks deiner Kunden laufen auf **Cloud-Hosts**: eigenen Linux-Hosts von dir, die du wie gewohnt über den Agent anbindest und dann in die CON10ER Cloud aufnimmst. Du verwaltest sie unter **Einstellungen › Server › Cloud-Hosts**: Dort siehst du je Host Stacks, Kunden und Auslastung und stellst die Obergrenzen ein. Kunden sehen nie, auf welchem Host etwas läuft, und auch keine Auslastung.

- **Neuen Server einrichten:** **Neuen Cloud-Host einrichten** zeigt dir einen Befehl für einen leeren Linux-Server, am besten mit Debian oder Ubuntu. Führe ihn dort als root aus. Er installiert Docker und gVisor, setzt die Firewall für Container und verbindet den Server. Vorher zeigt er, was er ändert, und fragt nach. Danach prüft CON10ER den Server, und du nimmst ihn auf. Bricht der Befehl ab, nennt er den Grund, zum Beispiel andere Container auf dem Server; geändert ist dann nichts.
- **Von Hand vorbereiten:** Die Kunden müssen vom Host getrennt sein (gVisor oder `userns-remap`), und eine Firewall muss den Weg ins interne Netz sperren. CON10ER prüft das bei der Aufnahme, so weit es geht. Die vollständige Anleitung steht in `docs/cloud-hosts.md`.
- **Vorhandenen Host aufnehmen:** auf den Knopf klicken und den Host wählen. Die Vorprüfung sagt dir, was noch fehlt; erst wenn sie grün ist, kannst du ihn aufnehmen. Hinweise halten dich nicht auf, etwa wenn IPv6 fehlt (BookStack und Paperless-ngx starten dann nicht) oder kein Zeitserver erreichbar ist (Joplin).
- **Plätze:** Jeder Host nimmt höchstens so viele Stacks auf, wie du einstellst (Standard 50). Neue Stacks gehen auf den Host mit dem kleinsten Anteil belegter Plätze. Sind alle voll oder offline, lesen Kunden, dass gerade kein Platz frei ist, und du bekommst einen Hinweis.
- **Nichts Neues mehr annehmen:** nimmt einen Host aus der Verteilung. Vorhandene Stacks bleiben dort.
- **Leeren:** zieht alle Stacks auf andere Hosts um, siehe [Stacks umziehen](#umziehen).
- **Entfernen:** geht erst, wenn keine Stacks, keine Daten von Kunden und keine offene Löschung mehr auf dem Host liegen.

Cloud-Hosts und die Einstellungen dazu ändern nur Plattform-Administratoren, nicht der Shop.

## Stacks umziehen {#umziehen}

Im Menü **…** eines Cloud-Hosts ziehst du Stacks auf einen anderen Host um. Der Kunde merkt davon höchstens „Wartung läuft, gleich wieder da“. Den Host sieht er nie.

- **Stack umziehen …:** ein einzelner Stack. CON10ER wählt den freiesten Host, oder du bestimmst ihn. Teilen sich Stacks eines Kunden Daten oder Netze, ziehen sie zusammen um.
- **Host leeren …:** alle Stacks nacheinander, zum Beispiel vor einer Wartung. Du siehst den Fortschritt, kannst abbrechen und bekommst am Ende eine Liste dessen, was nicht ging und warum. Danach lässt sich der Host entfernen.
- **Host verloren …:** Der Host antwortet nicht mehr. CON10ER baut die Stacks aus ihrer letzten Sicherung auf anderen Hosts neu auf. Vorher zeigt es dir, von wann jede Sicherung ist und welche Stacks keine haben.

Ein Stack steht nur still, während CON10ER seine Daten überträgt und vergleicht. Klappt etwas nicht, läuft er am alten Ort weiter. Angehaltene Stacks von gesperrten oder gekündigten Kunden bleiben angehalten.

Kommt ein verlorener Host zurück, laufen die umgezogenen Stacks dort nicht wieder an. Ihre alten Daten bleiben liegen, denn sie können neuer als die Sicherung sein. Auf der Seite **Cloud-Hosts** entscheidest du, wann CON10ER sie löscht.

> [!ACHTUNG]
> Wähle **Host verloren …** nur, wenn der Host wirklich ausgefallen ist. Alles, was nach der letzten Sicherung kam, fehlt danach.

## Obergrenzen, Adressen und Sicherung {#obergrenzen}

- **Obergrenzen** gelten für jeden Stack aller Kunden: Arbeitsspeicher, CPU und Prozesse je Container, Container je Stack und Speicherplatz. CON10ER misst jede Stunde. Stößt ein Stack an eine Grenze, bekommt der Kunde einen Hinweis ohne Zahlen, und du siehst die Messwerte. Neue Werte gelten für einen Container, sobald sein Stack neu deployt wird. Der Standard von 3072 MB je Container reicht für alle Apps im Katalog; die Summe der Obergrenzen darf größer sein als der Arbeitsspeicher des Hosts. Worauf du dabei achten musst, steht in `docs/cloud-hosts.md`.
- **Speicherplatz je Kunde** (Standard 50 GB): Zählt Volumes, Container und geladene Images auf allen Cloud-Hosts. Darüber lehnt CON10ER neue Images, Deploys und Stacks ab, bis der Kunde aufgeräumt hat. Was läuft, läuft weiter. Ein fast voller Host bekommt keine neuen Stacks, und du wirst gewarnt. Lässt sich ein Host mehrmals hintereinander nicht messen, meldet CON10ER es dir; bis dahin gelten die letzten Werte.
- **Domains:** Benutzt ein Kunde oder du selbst eine Domain, bekommt kein anderer Kunde eine darunter oder darüber. Ausnahmen trägst du in den Einstellungen der Cloud-Hosts unter **Freigegebene Domains** ein. Wildcards und DNS-Zonen direkt auf einer öffentlichen Endung wie `co.uk` bekommt kein Kunde, auch nicht mit Freigabe.
- **App-Domain:** Neue Stacks bekommen eine Adresse wie `blog-acme.con10er.cloud`. Du brauchst einen DNS-Eintrag `*.<App-Domain>` auf CON10ER Edge und ein Wildcard-Zertifikat. Unter **Einstellungen › Server › Cloud-Hosts › Einstellungen** siehst du, ob beides passt, und richtest es mit **Einrichten** oder **Per API eintragen** ein. Am einfachsten geht es [per API beim Anbieter](hb:domains/wildcard-zertifikate#anbieter-api). Kunden sehen davon nichts. Kein Kunde kann Adressen eines anderen übernehmen.
- **Backup-Ziel:** CON10ER sichert jede Nacht die Volumes aller Stacks und behält sie 7 Tage. Die neueste erfolgreiche Sicherung eines Stacks bleibt auch danach, solange es den Stack gibt. Jeder Kunde hat dort ein eigenes Repository mit eigenem Passwort. Das Ziel (S3, SFTP oder REST) muss nur dein CON10ER-Server erreichen, die Zugangsdaten kommen nie auf einen Cloud-Host. Ohne Ziel gibt es keine Sicherung.

## Shop verbinden {#shop-verbinden}

1. Öffne **Cloud-Kunden** und wähle unter **Shop-Anbindung** den Stack des Shops. CON10ER schlägt `con10er-shop` vor.
2. Klicke auf **Shop verbinden** und bestätige mit deinem zweiten Faktor (ohne zweiten Faktor mit deinem Passwort).
3. Klicke auf **Jetzt neu deployen**. Erst danach kennt der Shop das Token.

CON10ER legt dabei das Dienstkonto `shop` an. Seine Rolle `cloud-shop` enthält nur `cloud:manage`: Es kann Cloud-Mandanten verwalten und sonst nichts. Das Token schreibt CON10ER direkt in das Secret `CON10ER_CLOUD_TOKEN` des Stacks. Du bekommst es nicht zu sehen, und es steht weder im Audit-Log noch in den Server-Logs.

Die Compose-Datei des Shops muss das Secret weiterreichen, sonst weist die Seite darauf hin:

```yaml
services:
  shop:
    environment:
      CON10ER_CLOUD_TOKEN: ${CON10ER_CLOUD_TOKEN}
```

Verbinden, erneuern und trennen kann nur ein **Plattform-Administrator in seiner Anmeldesitzung** – weder ein API-Token noch der KI-Assistent.

> [!HINWEIS]
> Gibt es schon ein Konto `shop` oder eine Rolle `cloud-shop` mit anderen Rechten, ändert CON10ER daran nichts und bricht ab. Benenne sie um oder lösche sie, dann verbinde den Shop erneut.

### Token erneuern {#token-erneuern}

**Token erneuern** schreibt zuerst ein neues Token in das Secret. Das bisherige gilt weiter, bis der Shop das neue zum ersten Mal benutzt, höchstens 24 Stunden. Deploye den Shop in dieser Zeit neu, dann merkt er nichts vom Wechsel. Vermutest du, dass ein Token in falsche Hände geraten ist, nimm **Trennen** und verbinde neu: Das macht alle Token sofort ungültig.

### Trennen {#trennen}

**Trennen** widerruft das Token sofort und entfernt Dienstkonto und Secret. Ein Secret, das du selbst geändert hast, bleibt stehen. Bis du den Shop wieder verbindest, kann er keine Arbeitsbereiche anlegen oder ändern. Bestehende Kunden arbeiten weiter.

## Die Liste {#liste}

| Status | Bedeutung |
|---|---|
| **Testphase** | läuft bis zum angegebenen Datum; meldet sich der Shop 3 Tage danach nicht, bekommst du einen Hinweis im Eingang |
| **aktiv** | bezahltes Abo |
| **Zahlung offen** | der Shop hat eine fehlgeschlagene Zahlung gemeldet, der Kunde arbeitet weiter |
| **gesperrt** | keine Anmeldung, API-Token des Mandanten ohne Wirkung, Stacks auf Cloud-Hosts angehalten |
| **gekündigt** | nur lesen bis zum angegebenen Datum, danach Löschung; Stacks auf Cloud-Hosts angehalten |

**Öffnen** ist die [Ansicht übernehmen](hb:mandanten/ansicht-uebernehmen) mit Grund und Eintrag im Audit-Log des Kunden.

## Limits ändern {#limits}

**Limits ändern …** überschreibt Stacks und Benutzer des Plans, z. B. aus Kulanz. Der Grund steht im Audit-Log. Eigene Limits bleiben auch bei einem Planwechsel; **Auf Plan zurücksetzen** hebt sie auf. Funktionen wie SSO oder Vier-Augen-Freigaben folgen immer dem Plan.

## Firmenanmeldung der Kunden {#sso}

Administratoren mit Plan Team oder Business richten ihren OIDC-Anbieter selbst ein, siehe [Firmenanmeldung](hb:zugriff/firmenanmeldung). Dein Server ruft die Adressen dieser Anbieter ab, aber nur über `https` und nur unter öffentlichen Adressen; `CON10ER_IDP_ALLOW_PRIVATE` und `CON10ER_IDP_ALLOW_HOSTS` gelten für sie nicht. Unter **Einstellungen › Server › Anmeldung (SSO)** siehst du nur deine eigenen, serverweiten Anbieter; diese erscheinen wie bisher auf der Anmeldeseite.

Beim Löschen eines Mandanten verschwinden seine Anbieter und Verknüpfungen. Die Server-Komplettsicherung enthält sie, die Komplettsicherung eines Mandanten nicht: Nach einem Umzug richtet der Kunde den Anbieter neu ein.

## Sperren {#sperren}

**Sperren …** meldet alle Benutzer des Mandanten ab und verhindert neue Anmeldungen. Offene Terminals enden, neue Aufträge an seine Hosts werden abgelehnt. **Entsperren** stellt den Zustand wieder her, der zum Abo passt. Der Shop kann den Zustand mit dem nächsten Abo-Ereignis wieder ändern.

Bei **gesperrt** und **gekündigt** hält CON10ER alle Container des Kunden auf deinen Cloud-Hosts an:

- Volumes und Sicherungen bleiben, die tägliche Sicherung läuft weiter.
- Die Adressen antworten mit einer neutralen Seite „Gerade nicht verfügbar“, ohne Grund.
- Auch ein Neustart des Hosts startet die Container nicht. Dafür setzt CON10ER ihre Neustart-Regel so lange auf `no`.
- Ist ein Host ohne Verbindung, holt CON10ER das Anhalten oder Starten nach, sobald er zurück ist.
- Container auf den eigenen Hosts des Kunden laufen weiter.

Wird der Kunde wieder aktiv, starten genau die Container, die CON10ER angehalten hat, mit ihrer alten Neustart-Regel. Was der Kunde vorher selbst gestoppt hatte, bleibt gestoppt. Klappt das Anhalten oder Starten mehrmals nicht, bekommst du einen Hinweis im Eingang.

## Löschung {#loeschung}

Ein gekündigter Kunde wird zum Löschdatum automatisch gelöscht. Seine Administratoren und der Vertragspartner, den der Shop nennt, bekommen 7 Tage und 1 Tag vorher eine E-Mail mit dem Hinweis, dass sie das Abo bis dahin im Kundenbereich des Shops **wieder aktivieren** können. Haben beide dieselbe Adresse, kommt nur eine E-Mail. Der Shop schreibt dazu nichts mehr. CON10ER prüft einmal pro Stunde.

**Ohne Ankündigung wird nichts gelöscht:** CON10ER löscht erst, wenn der E-Mail-Server die Ankündigung für jede dieser Adressen angenommen hat und das darin genannte Datum erreicht ist. Klappt der Versand nicht, versucht CON10ER es jede Stunde wieder. Ist es für die Ankündigung zu spät geworden (weniger als 1 Tag), verschiebt sich die Löschung auf 7 Tage nach der E-Mail. Wartet eine Löschung, bekommst du einen Hinweis im Eingang. Prüfe dann den E-Mail-Versand und die Adressen.

Auf den Cloud-Hosts entfernt CON10ER alle Container, Volumes und Netze des Kunden und danach seine täglichen Sicherungen. Ist ein Host oder das Backup-Ziel gerade nicht erreichbar, holt CON10ER das nach, sobald es geht. Bis dahin steht die Löschung in der Übersicht der Cloud-Hosts.

Entfernt werden außerdem Hosts, Stacks, Benutzer, Tresor, Zeitpläne, Domains und alles andere, was dem Mandanten gehört, dazu Terminal-Aufzeichnungen und seine **Komplettsicherungen** – auf dem Server und auf seinen Backup-Zielen. Erreicht CON10ER ein Backup-Ziel nicht, löscht es den Mandanten trotzdem und nennt die übrig gebliebenen Dateien im Eintrag `cloud.tenant.delete` deines Audit-Logs.

Es bleiben:

- das **Audit-Log**, weil seine Einträge über Prüfsummen verkettet sind. Es enthält weiterhin Namen, E-Mail- und IP-Adressen von Personen des Kunden. Einzelne Einträge zu ändern, würde die Kette brechen.
- ein Eintrag mit Kennung, Abo-Nummer, Plan und Zeitpunkten, damit der Shop den Verlauf nachvollziehen kann. Firmenname und Kurzname ersetzt CON10ER durch `deleted-` und den Anfang der Kennung,
- auf dem Backup-Ziel deiner Cloud-Hosts manchmal ein **leerer Ordner**: CON10ER räumt ihn bei S3 und SFTP (mit SSH-Schlüssel) mit weg, auf einem REST-Server bleibt er stehen, bei Backblaze B2 können Reste bleiben,
- deine eigenen **Server-Sicherungen**, bis ihre Aufbewahrung abläuft. Auch sie enthalten die Daten des Kunden.
- Snapshots, die der Kunde mit eigenen Backup-Richtlinien auf eigene Ziele geschrieben hat.

> [!ACHTUNG]
> Wie lange du diese Daten aufbewahren darfst oder musst, hängt von deinen Verträgen und dem Datenschutzrecht ab. Kläre das, bevor du CON10ER Cloud verkaufst.
