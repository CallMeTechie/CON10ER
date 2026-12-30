# Changelog

Alle nennenswerten Änderungen an CON10ER stehen in dieser Datei. Das Format folgt
[Keep a Changelog](https://keepachangelog.com/de/1.1.0/), die Versionen folgen
[Semantic Versioning](https://semver.org/lang/de/).

## [Unreleased]

### Behoben

- **CON10ER Cloud einschalten:** `CON10ER_CLOUD=on` in der `.env` wirkt jetzt. Die mitgelieferte `compose.yaml` gab den Schalter nicht an den Server weiter. Bei bestehenden Installationen bringt das Installationsskript mit `--update` die neue Datei. Wie andere Variablen an den Server kommen, steht jetzt in der [Konfigurationsreferenz](docs/konfiguration.md#weitere-variablen-an-den-server-geben).

## [0.15.0] – 2026-12-29

Der KI-Assistent installiert Apps wieder auch ohne eigene Domain. Der Betreiber der CON10ER Cloud kann die Stacks seiner Kunden auf einen anderen Cloud-Host umziehen. Die Datenbank bekommt zwei neue Tabellen (Migration 87).

### Hinzugefügt

- **Stacks umziehen:** Unter Einstellungen › Server › Cloud-Hosts zieht der Betreiber einen Stack oder alle Stacks eines Hosts um. CON10ER überträgt die Daten direkt, ohne Backup-Ziel, vergleicht jede Datei und räumt den alten Host erst auf, wenn der Stack auf dem neuen läuft. Klappt etwas nicht, läuft der Stack am alten Ort weiter, auch nach einem Neustart von CON10ER mitten im Umzug.
- **Host verloren:** Antwortet ein Cloud-Host nicht mehr, baut CON10ER seine Stacks aus der letzten Sicherung auf anderen Hosts neu auf. Vorher steht da, von wann jede Sicherung ist und welche Stacks keine haben. Kommt der Host zurück, laufen die Stacks dort nicht wieder an, und der Betreiber entscheidet, wann die alten Daten gelöscht werden.
- **Kunden** lesen währenddessen „Wartung läuft, gleich wieder da“, auch auf den Adressen ihrer Apps. Verfügbarkeitsprüfungen melden in dieser Zeit keinen Ausfall, geplante Aufgaben des Stacks warten.
- **API:** `GET`/`POST /cloud/moves`, `POST /cloud/moves/{moveId}/cancel`, `GET /cloud/hosts/{envId}/stacks`, `DELETE /cloud/leftovers/{leftoverId}`, das Feld `leftovers` in `GET /cloud/hosts` und der Wert `maintenance` in `hold` eines Stacks.

### Geändert

- **Cloud-Host entfernen:** geht nicht mehr, solange dort Volumes von Kunden liegen, auch solche ohne Stack. Ein Host ohne Verbindung lässt sich entfernen, sobald kein Stack mehr zu ihm gehört; offene Löschungen holt CON10ER nach, falls er zurückkommt.
- **KI-Assistent in der CON10ER Cloud:** Er kennt die Regeln der Cloud: Ziel, automatische Adresse, Grenzen des Plans und was dort nicht geht. Werkzeuge für den Server gibt es für Kunden nicht mehr, die für Hosts, Backup-Ziele, Swarm und Kubernetes nur in Plänen mit eigenen Hosts. Sind alle Stacks belegt, sagt er es sofort, statt einen Plan zur Freigabe anzulegen, der nicht laufen kann.
- **CON10ER Cloud, Texte:** Wer keine eigenen Hosts hat, liest in der Ankündigung der Löschung nichts mehr von Servern. **Domains** und **Container** nennen mit eigenen Hosts die CON10ER Cloud statt „dieser Server“. Ist ein Host nicht verbunden, zeigt die Adresse Besuchern eine neutrale Seite; im Zugriffsprotokoll steht weiter „offline“.
- **API:** `GET /support/status` antwortet Kunden der CON10ER Cloud mit 403 `cloud_not_supported`. `database` in `GET /backup-overview` fehlt bei ihnen und ist jetzt optional.

### Behoben

- **KI-Assistent installiert Apps wieder ohne eigene Domain:** Seit 0.14.0 schlug jede Installation mit `app_install` fehl („$result:N muss auf einen früheren Schritt …“), außer sie lief über `app_publish`. Betroffen waren alle Installationen, nicht nur die Cloud.
- **Pläne des KI-Assistenten für Adressen** nennen CON10ER Edge, wenn es der Eingang ist, statt „keine GateControl-Verbindung, nur intern erreichbar“.

### Sicherheit

- **CON10ER Cloud:** Kunden konnten über die API und den KI-Assistenten Angaben zum Server des Betreibers lesen: Name und interne IP-Adressen (`GET /dns/server`), freien und belegten Speicherplatz, Datenbank und Lizenzzustand (`GET /support/status`), Pfad der Datenbankdatei (`GET /backup-overview`), Zahl aller Zertifikate (`GET /proxy/settings`) und Ordner der Compose-Dateien in den Labels der Container. Das ist jetzt zu. Zugangsdaten und Daten anderer Kunden waren nicht dabei. Die Labels verschwinden mit dem nächsten Deploy eines Stacks.

## [0.14.1] – 2026-12-28

Dashboard mit breitem Diagramm und zwei weiteren Bildern. Die Datenbank ändert sich gegenüber 0.13.0 nicht.

### Geändert

- **Dashboard:** Das Diagramm „Auslastung aller Hosts“ nutzt die ganze Breite der Karte. Die Karten „Auslastung aller Hosts“ und „Braucht Aufmerksamkeit“ haben Hintergrundbilder.

## [0.14.0] – 2026-12-28

Der KI-Assistent erledigt Aufgaben selbständig, schickt eine Nachricht je Aufgabe und liegt über der Seite, statt sie zu verkleinern. Die Datenbank ändert sich gegenüber 0.13.0 nicht.

### Vor dem Update prüfen

- **Der KI-Assistent fragt in der Stufe „Selbständig“ kaum noch nach.** Installieren, Deployen, Neustarten, Stoppen, Adressen und DNS laufen im eingebauten Chat sofort. Eine Freigabe braucht weiter, was löscht, einem Container Zugriff auf den Server gibt, Vorhandenes ersetzt, eine nicht genannte Adresse verwendet oder Benutzer, Rechte und Einstellungen betrifft. Willst du das nicht, stell unter Einstellungen › Mandant › KI-Assistent › Freigabe-Stufen die höchste Stufe auf „Immer fragen“; jede Person kann das auch für sich am Zahnrad im Chat. MCP, Tokens und Fernsupport brauchen weiter für jede Änderung eine Freigabe.

### Hinzugefügt

- **Zugang zur App im Chat:** Hat der KI-Assistent eine App installiert oder einen Stack ausgerollt, zeigt die Karte des Plans Adresse, Zustand, Benutzer, erzeugte Passwörter und die gesetzten DNS-Einträge. Passwörter sind verdeckt; Anzeigen und Kopieren brauchen `stack:secrets.read` und stehen im Audit-Log. Das Sprachmodell bekommt die Werte nie.
- **API:** Felder `loginUser` und `secrets` (Name, Bezeichnung, `canReveal`) an `GET /stacks/{stackId}/entry`.

### Geändert

- **Eine Nachricht je Aufgabe:** Gibst du dem Assistenten im Chat eine Aufgabe, bekommst du per E-Mail und über die Benachrichtigungskanäle nur noch eine Nachricht, wenn alles fertig ist, statt je Plan, Freigabe und Deploy eine. Deine eigene Freigabe im Chat wird nicht mehr gemeldet.
- **Strengere Prüfung nach einem Deploy:** Die Container müssen 20 Sekunden ohne Neustart laufen. Eine Absturzschleife fällt damit auf. Container, die ihre Arbeit erledigt und sich fehlerfrei beendet haben, etwa eine Migration, gelten nicht mehr als Fehler. Die Prüfung läuft jetzt nach jedem Deploy und jeder Installation durch den Assistenten, auch ohne „Zurückrollen“.
- **Seitenleiste des KI-Assistenten und der Hilfe:** Sie liegt jetzt immer über der Seite. Karten und Tabellen behalten ihre Größe, wenn du sie öffnest, schließt oder breiter ziehst. **Esc** schließt sie in jeder Fensterbreite. **Zeig mir** klappt sie ein, wenn sie die Änderung verdecken würde.

### Behoben

- **Schwachstellen › SBOM & Lizenzen:** Ohne vorhandenen SBOM-Scan zeigte der Reiter nur „500 – Etwas ist schiefgelaufen“.
- **App unter einer schon belegten Adresse:** Der Assistent erkennt das vorher und fragt nach, statt die Installation halb auszuführen.
- **Einstellungen › Mandant › KI-Assistent:** Die Knöpfe **Freigabe-Stufen**, **Werkzeuge** und **Not-Aus** wechselten nur die Adresse, nicht den Inhalt.
- **Benutzer & Rollen:** Nach dem Öffnen eines Benutzerprofils kam beim Wechsel der Reiter das Profil statt der Benutzerliste zurück.

## [0.13.2] – 2026-12-28

Unterhaltungen mit dem KI-Assistenten brechen nicht mehr ab. Die Datenbank ändert sich gegenüber 0.13.0 nicht.

### Behoben

- **KI-Assistent:** Nach einem Seitenwechsel oder am nächsten Tag brach eine laufende Unterhaltung mit „Nachricht konnte nicht verarbeitet werden“ ab (HTTP 400, „Invalid signature in thinking block“). CON10ER schickt dem Modell frühere Denkschritte jetzt nur noch innerhalb derselben Antwort zurück. Auch abgebrochene Unterhaltungen lassen sich fortsetzen, ebenso im Fernsupport.

## [0.13.1] – 2026-12-28

Hintergrundbilder für das Dashboard. Die Datenbank ändert sich gegenüber 0.13.0 nicht.

### Geändert

- **Dashboard:** Die Karten Container, Stacks, Hosts und Backups haben Hintergrundbilder.

## [0.13.0] – 2026-12-27

CON10ER verwaltet DNS-Einträge bei OVH mit einem Dienstkonto, und der KI-Assistent richtet eine App unter einer Domain vollständig ein.

### Vor dem Update prüfen

- **Sicherung anlegen.** Das Update ändert die Datenbank (Migration 00086). Eine ältere Version startet danach nicht mehr mit ihr.

### Hinzugefügt

- **Der Assistent richtet eine App unter einer Domain vollständig ein:** Ein Satz wie „Ich möchte Nextcloud unter cloud.example.de erreichen“ genügt. Er legt die Subdomain beim DNS-Anbieter mit CON10ER als Ziel an, wählt Stack-Namen und freie Ports, installiert die App, holt das Zertifikat, wartet, bis die Adresse antwortet, und nennt sie dir. Ohne Freigabe läuft das nur, wenn du es an der DNS-Zone erlaubt hast, App und Domain selbst in den Chat schreibst und nichts Vorhandenes verändert wird; sonst ist es ein Plan mit einer einzigen Freigabe. Neues Werkzeug `app_publish`, auch über MCP (dort immer mit Freigabe). Anleitung im Handbuch unter KI-Assistent.
- **OVH-Dienstkonto:** CON10ER verwaltet DNS-Einträge bei OVH jetzt auch mit einem Dienstkonto (Client-ID und Client-Secret). Unter Domains › DNS & Zertifikate gibst du den Zugang mit **OVH-Dienstkonto verbinden** einmal ein, siehst alle Zonen und übernimmst die gewünschten auf einmal. Neue Domains findet **Zonen neu abrufen** ohne erneute Eingabe. CON10ER zeigt die nötigen Aktionen der Richtlinie zum Kopieren und nennt genau, welches Recht fehlt. Die drei Schlüssel funktionieren weiter.
- **Selbständige Adressen je Zone:** Ein Schalter an jeder DNS-Zone erlaubt dem KI-Assistenten, dort neue Adressen ohne Rückfrage anzulegen. Standard ist aus. Umlegen kann ihn nur ein Mensch in seiner eigenen Anmeldung.
- **API:** `POST /dns/access/zones`, `POST /dns/access/zones/take-over`, Feld `assistantNames` an DNS-Zonen.

### Behoben

- **Erzeugte Passwörter nach einer Installation durch den Assistenten** standen im Ergebnis des Plans und damit im Chat. Jetzt nennt er nur noch ihre Namen; den Wert zeigt die Seite des Stacks.

## [0.12.0] – 2026-12-23

Der KI-Assistent fragt weniger nach, Scans sagen, ob etwas zu tun ist, persönliche Daten im Audit-Log sind verdeckt und löschbar, und der App-Katalog hat zwei neue Apps.

### Vor dem Update prüfen

- **Sicherung anlegen.** Das Update ändert die Datenbank (Migration 00083). Eine ältere Version startet danach nicht mehr mit ihr; zurück geht es nur über eine Sicherung von vorher.
- **Das Audit-Log wird einmalig umgestellt**, im Hintergrund, während CON10ER läuft. Eine Million Einträge brauchen einige Minuten. SQLite schreibt die Datenbank am Ende einmal neu und braucht dafür kurz freien Platz von etwa der doppelten Größe der Datenbank.
- **API und Skripte:** `GET /audit` und der CSV-Export liefern Namen, E-Mail- und IP-Adressen jetzt teilweise verdeckt. Wertest du sie aus, nutze die Konto-ID (`actorId`) oder den Export mit `reveal=true`.
- **Der KI-Assistent arbeitet im eingebauten Chat jetzt standardmäßig „Selbständig“:** Wenige unkritische Aktionen führt er ohne Freigabe aus: Scans und Prüfungen ohne Kosten, eine Sicherung nach einer vorhandenen Richtlinie, ein schon geladenes Image erneut laden, nach neuen Image-Versionen sehen, einen gestoppten Container starten. Alles andere braucht weiter eine Freigabe. Willst du das nicht, stell unter Einstellungen › Mandant › KI-Assistent › Freigabe-Stufen die höchste Stufe auf „Immer fragen“; jede Person kann das auch für sich am Zahnrad im Chat. Gibt bei euch immer eine zweite Person Änderungen frei, ändert sich nichts. MCP, Tokens und Fernsupport brauchen weiter für jede Änderung eine Freigabe.

### Hinzugefügt

- **DispliX im App-Katalog:** Digital Signage, Türschilder und Bildschirm teilen, mit PostgreSQL und auf Wunsch dem Relay für DispliX Share. Das Image ist privat; das Formular sagt vor dem Installieren, dass der Lizenzschlüssel als Registry-Zugang in den Tresor gehört.
- **Dev-Box im App-Katalog:** ein Debian zum Entwickeln im Terminal mit Git, GitHub CLI, Node.js, Python und tmux, vorbereitet für Claude Code (der Container installiert es beim ersten Start mit dem Installer von Anthropic). Der GateControl-Agent ist dabei: Mit Adresse und Geräte-Code im Formular verbindet sich die Dev-Box von selbst und ist per SSH erreichbar, ohne offenen Port. Image `ghcr.io/callmetechie/con10er-dev-box` (`amd64`, `arm64`). Anleitung im Handbuch unter App-Vorlagen › Dev-Box.
- **App-Vorlagen:** Passwörter mit `optional: true` gibt der Benutzer ein, leer bleiben sie leer.
- **Cloud-Host mit einem Befehl:** Unter Einstellungen › Server › Cloud-Hosts zeigt **Neuen Cloud-Host einrichten** einen Befehl für einen leeren Linux-Server. Das Skript `cloud-host.sh` prüft den Server, installiert Docker und gVisor, ergänzt `daemon.json`, setzt Firewall und Grenzen für den Docker-Dienst, verbindet den Agent und testet das Ergebnis. Es bricht vor jeder Änderung ab, wenn der Server nicht leer ist, und ändert beim zweiten Lauf nichts mehr. `--check` prüft nur. Das Skript liegt signiert an jedem Release. Anleitung: [docs/cloud-hosts.md](docs/cloud-hosts.md).
- **API:** `POST /environments/{id}/enrollment` liefert Plattform-Administratoren zusätzlich `cloudHostCommand`, solange CON10ER Cloud eingeschaltet ist.
- **Aufdecken mit dem Auge:** Mit dem neuen Recht `audit:reveal` (vordefiniert nur in der Rolle Administrator) zeigst du die Angaben eines Eintrags oder aller gezeigten Einträge vollständig. Jedes Aufdecken steht selbst im Audit-Log. Verlässt du die Seite, sind sie wieder verdeckt.
- **Persönliche Daten löschen:** Unter Audit-Log › Persönliche Daten löschst du die Angaben zu einem gelöschten Benutzer endgültig. Der Betreiber kann sie außerdem nach einer Frist automatisch löschen lassen (Standard: aus). Die Einträge bleiben und zeigen „gelöscht“.
- **API:** `POST /audit/reveal`, `GET /audit/personal`, `POST /audit/personal/erase`, `PUT /audit/personal/retention`, Filter `actorId` bei `GET /audit`, `reveal` bei `GET /audit/export`; Felder `personal` in Audit-Einträgen sowie `erased`, `brokenBefore` und `converting` im Prüfergebnis.
- **Einordnung auf der Ergebnisseite von Scans:** Eine Karte sagt sofort, ob etwas zu tun ist („Nichts zu tun“, „Bald aktualisieren“, „Jetzt handeln“), warum, und empfiehlt höchstens drei Schritte. Feste Regeln antworten immer, auch ohne KI: Schweregrad, vorhandene Korrektur, Alter von Scan und Datenbank, läuft der Container, ist er von außen erreichbar, gibt es einen neueren Stand des Images. Auch für die Host- und die Kubernetes-Prüfung, als Spalte in der Scan-Liste, im Export (Markdown, JSON) und in den Werkzeugen `get_scan`, `list_scans` und `get_module_run`.
- **Ausnahmen in der Einordnung:** Funde mit einer gültigen Ausnahme zählen nicht mit, nach derselben Regel wie beim Deploy. Die Karte nennt Anzahl und frühestes Ablaufdatum; Zähler und Fundliste bleiben vollständig. Ändern sich die Ausnahmen, gilt sofort die neue Einordnung.
- **KI-Einordnung:** Mit KI-Zugang erklärt die KI das Ergebnis, sobald es jemand mit `assistant:use` zum ersten Mal öffnet. Genau eine Anfrage je Scan, Sprache und Stand der Ausnahmen, danach gespeichert; sie zählt zu Verbrauch und Monatslimit des Mandanten. Die Regeln sind die Untergrenze, unbelegte Behauptungen, Links und Befehle verwirft CON10ER. An die KI gehen nur Zahlen, die wichtigsten Funde, der Image-Name und die Lage des Containers. Abschalten unter Einstellungen › Mandant › Scanner › Scanner-Auswahl.
- **API:** `/scans/{scanId}/assessment`, `/scan-modules/runs/{runId}/assessment`, `/settings/scanning/assessment`, Feld `assessment` in Scan-Listen und im JSON-Export; Audit-Aktionen `scan.assess` und `tenant.scanning.assessment`.
- **KI-Einstellungen am Zahnrad:** Oben im Chat und in der Seitenleiste wählst du, wie selbständig der Assistent für dich arbeitet: „Nur ansehen“, „Immer fragen“ oder „Selbständig“. Dazu stehen dort Backup vor Änderungen, Aktionen am Tag und das Modell. Der Mandant legt die höchste erlaubte Stufe fest.
- **Ohne Nachfrage ausgeführt:** Was der Assistent selbständig macht, zeigt der Chat als eigene Karte. Im Audit-Log steht es als selbständig durch den Assistenten, mit der Person, für die er gehandelt hat. Auch jede Änderung der Stufe steht dort.
- **Verlauf neben dem Chat:** Die Seite KI-Assistent zeigt deine letzten Unterhaltungen mit Datum als Liste; auf dem Handy stehen sie im Verlaufsmenü.

### Geändert

- **App-Katalog:** jetzt 42 Apps, 28 davon auch in der CON10ER Cloud. DispliX bleibt nach der Installation hinter der Anmeldung von CON10ER, bis du die erste Einrichtung bestätigst.
- **Audit-Log teilweise verdeckt:** Namen, E-Mail- und IP-Adressen erscheinen überall als `ma***`, `m***@e***.de` oder `203.0.***.***`, der Browser nur mit Name und System. Der Server verdeckt sie; der KI-Assistent bekommt sie nie vollständig. System- und Dienstkonten bleiben lesbar.
- **Der Filter „Akteur“** findet ohne `audit:reveal` nur System- und Dienstkonten und den eigenen Namen.
- **Komplettsicherung mit Audit-Log** braucht zusätzlich `audit:reveal`, weil die verschlüsselte Datei alle Namen enthält. Bestehende Zeitpläne laufen weiter.
- **Gelöschte Cloud-Kunden:** Ihre persönlichen Daten verschwinden aus ihrem Audit-Log und aus dem des Betreibers, auch die von Kunden, die schon vor dem Update gelöscht wurden.
- **Der KI-Assistent fragt weniger nach:** Er sieht nach, prüft und legt Pläne an, ohne vorher zu fragen. Die Freigabe des Plans ist die einzige Nachfrage. Ist ein Plan gelaufen, prüft er das Ergebnis selbst und berichtet kurz.
- **Ankündigung der Löschung in der CON10ER Cloud:** Nur noch CON10ER schreibt 7 Tage und 1 Tag vorher, und zwar den Administratoren und dem Vertragspartner, den der Shop nennt; je Adresse eine E-Mail. API: `contactEmail` und `contactLang` bei `PATCH /cloud/tenants/{id}`, `contactEmail` in der Antwort. Migration 00082.

### Behoben

- **Dienste mit einem Port über UDP und TCP** (z. B. TURN, DNS, SIP) behalten beide Ports auf dem Host. Bisher machte CON10ER beim Einrichten der Domain aus dem TCP-Teil eine eigene Route und nahm ihn dem Container weg.
- **App-Formular auf dem Handy:** Beschreibungen von Geheimnissen und Volumes überlappen nicht mehr mit den Knöpfen.
- **`install.sh --update`** behauptete bei Installationen mit CON10ER Edge und laufendem HTTPS, die Weboberfläche sei nur auf dem Server selbst erreichbar. Jetzt steht dort die öffentliche Adresse.
- **Ergebnisseite eines Scans:** Das Etikett „Vernachlässigbar“ läuft nicht mehr aus seinem Feld.
- **KI-Assistent, Verlauf:** Ein Klick auf eine frühere Unterhaltung öffnet sie wieder. Vorher änderte sich nur die Adresse, der Chat blieb leer. Zurück, Vor, Neuladen und Links mit `?c=` funktionieren ebenso; der Link zu einer gelöschten Unterhaltung sagt, dass es sie nicht mehr gibt.
- **Keine leeren Unterhaltungen mehr:** Eine Unterhaltung entsteht erst mit der ersten Nachricht. Bereits vorhandene leere erscheinen nicht mehr im Verlauf.
- **Keine Löschung ohne Ankündigung:** CON10ER löscht einen gekündigten Cloud-Kunden erst, wenn der E-Mail-Server die Ankündigung für alle Empfänger angenommen hat und das genannte Datum erreicht ist. Fehlgeschlagene E-Mails wiederholt es stündlich; vorher ging eine solche E-Mail verloren und die Löschung lief trotzdem. Kommt die Ankündigung zu spät, verschiebt sich die Löschung auf 7 Tage danach. Wartet eine Löschung, steht ein Hinweis im Eingang des Betreibers.

### Sicherheit

- **Prüfkette mit Abdruck:** Persönliche Daten liegen in einer eigenen Tabelle, die Kette enthält nur einen Abdruck mit zufälligem Salz. Nach dem Löschen geht die Prüfung weiter auf. War das alte Log schon beschädigt, meldet die Prüfung das dauerhaft.

## [0.11.0] – 2026-12-22

CON10ER Cloud (Standard aus), Wildcard-Zertifikate per API beim DNS-Anbieter und Schutz für neue Apps mit öffentlicher Adresse.

### Vor dem Update prüfen

- **Adresse der Oberfläche:** Ist die öffentliche Adresse bekannt, erreichst du CON10ER über CON10ER Edge nur noch unter seinen eigenen Namen, unter IP-Adressen und im Heimnetz. Nutzt du einen weiteren öffentlichen Namen, trag ihn nach dem Update unter Domains › Eingang › Ändern ein. Port 8080 und die IP-Adresse funktionieren wie bisher.
- **Git-Webhooks über reines HTTP** an einen nicht eingetragenen Namen bekommen 404 statt einer Weiterleitung. Stell sie auf HTTPS um.

### Hinzugefügt

- **CON10ER Cloud** (`CON10ER_CLOUD=on`, Standard aus): Ein Shop legt für jedes Abo über die Cloud-Schnittstelle einen Mandanten mit Administrator an und verschickt die Einladung. Pläne Start (3 Stacks, 3 Benutzer), Team (10/10, eigene Server, SSO, Vier-Augen-Freigaben, Alarme) und Business (30/unbegrenzt, Export des Audit-Logs, bevorzugter Support). Limits greifen auf jedem Weg: beim Anlegen, im App-Katalog, bei Git-Stacks, beim Übernehmen, beim Einspielen einer Komplettsicherung und über Assistent und MCP, für Benutzer auch beim Einladen und bei der ersten Anmeldung über SSO; Vorhandenes läuft immer weiter.
- **Stacks in der CON10ER Cloud:** Kunden brauchen keinen eigenen Server. Als Ziel wählen sie „CON10ER Cloud“; CON10ER verteilt die Stacks auf die Cloud-Hosts des Betreibers, ohne dass Kunden Host, Auslastung oder andere Kunden sehen. Ein Docker-Filter mit eigenen Namen, Obergrenzen und einer Positivliste trennt die Kunden; Compose-Dateien werden vorher geprüft, alle Stellen auf einmal. Automatische Adresse `<stack>-<kurzname>.<App-Domain>`, tägliche Sicherung mit Zurücksetzen, Hinweis an Kunde und Betreiber, wenn ein Stack an eine Obergrenze stößt.
- **App-Katalog in der CON10ER Cloud:** 27 der 40 Apps laufen dort, darunter Paperless-ngx, Immich und Audiobookshelf mit Volumes statt Ordnern. Kunden ohne eigene Hosts sehen nur diese; sonst kennzeichnet die API die übrigen (`cloud`, `cloudHidden`), und Vorschau und Installation lehnen sie mit `cloud_app_unsupported` ab. Apps kennen ihre automatische Adresse schon beim ersten Start, und Apps ohne eigene Anmeldung bekommen den Routen-Login ihrer Vorlage. Auf eigenen Hosts bleibt alles beim Alten; die Immich-Vorlage bindet `/etc/localtime` nicht mehr ein, die Zeitzone kommt wie bisher aus `TZ`.
- **Cloud-Hosts** (Plattform-Administratoren): Hosts mit gVisor oder `userns-remap` nach einer Vorprüfung aufnehmen, Plätze festlegen, aus der Verteilung nehmen; Obergrenzen, App-Domain und Backup-Ziel einstellen. Beim Löschen eines Kunden entfernt CON10ER Container, Volumes, Netze und Sicherungen, bei einem Host ohne Verbindung später. Anleitung: [docs/cloud-hosts.md](docs/cloud-hosts.md).
- **Compose-Dateien von Cloud-Mandanten** dürfen auch auf eigenen Hosts keine lokalen Pfade und keine Build-Kontexte benutzen, weil Compose auf dem Server des Betreibers läuft.
- **Abo-Zustände:** Testphase, aktiv, Zahlung offen, gesperrt (keine Anmeldung, API-Token wirkungslos, offene Terminals enden) und nur lesen (ansehen, eigenes Konto, Komplettsicherung; Änderungen und Aufträge abgelehnt). Gesperrt und gekündigt halten die Stacks auf den Cloud-Hosts an, ihre Adressen zeigen eine neutrale Seite; Volumes und Sicherungen bleiben, Container auf eigenen Hosts laufen weiter. Läuft das Abo wieder, starten genau die angehaltenen Container von selbst, auch nach einem Neustart oder Ausfall des Hosts. Gekündigte Mandanten bekommen 7 Tage und 1 Tag vorher eine E-Mail mit dem Hinweis auf „Wieder aktivieren“ im Kundenbereich und werden dann mit Komplettsicherungen (auf dem Server und auf ihren Backup-Zielen) und Terminal-Aufzeichnungen gelöscht. Das Audit-Log bleibt.
- **Schutz der Cloud-Kunden voreinander:** Zugangsdaten des Backup-Ziels kommen nie auf einen Cloud-Host: Dort liest ein Hilfscontainer ohne Netz die Volumes, `restic` läuft auf der Seite des Servers. Jeder Kunde hat ein eigenes Repository mit eigenem Passwort. Die Sicherung geht reihum, mit Zeitbudget und Grenzen für Größe und Dateizahl, und wiederholt Abgebrochenes. Domains unter oder über der eines anderen Kunden oder des Betreibers lehnt CON10ER ab (`domain_conflict`), der Betreiber kann sie freigeben. `scale` zählt bei den Containern je Stack mit, auf eigenen Hosts gelten höchstens 100; Compose-Aufrufe laufen je Kunde begrenzt, mit Frist und Speichergrenze. `.env`-Zeilen mit Sonderzeichen vor dem `=` umgehen die Sperre reservierter Namen nicht mehr. Löschen und Deployen eines Stacks schließen sich aus; Container ohne Stack räumt CON10ER auf und meldet sie.
- **Speicherplatz je Cloud-Kunde** (Standard 50 GB): zählt alle Volumes, auch anonyme und die gelöschter Stacks, beschreibbare Schichten und geladene Images. Darüber lehnt CON10ER neue Images, Deploys und Stacks mit `storage_full` ab, was läuft, läuft weiter. Unbenutzte Images der Kunden räumt es auf. Ein fast voller Host bekommt keine neuen Stacks, der Betreiber wird gewarnt. Die Vorgabe für den Arbeitsspeicher ist 3072 MB je Container.
- **Wildcard-Zertifikate per API beim DNS-Anbieter** (Pro): CON10ER setzt den Eintrag `_acme-challenge` selbst bei Cloudflare, Hetzner, INWX, IONOS, OVH oder deSEC, wartet, bis alle Nameserver der Zone ihn zeigen, und löscht ihn wieder. Fremde TXT-Einträge bleiben. Eine eigene Zone oder ein CNAME ist nicht mehr nötig. Die Live-Prüfung nennt, was fehlt: Zugang, Zone, Recht oder nur etwas Zeit. API: Weg `provider_api` bei `/edge/wildcards`.
- **OVH als DNS-Anbieter** (EU, Kanada, USA) für Wildcard-Einträge, DynDNS und Wildcard-Zertifikate. CON10ER verlinkt die OVH-Seite zum Erstellen der Schlüssel, die Rechte sind schon ausgefüllt und gelten nur für die eine Zone.
- **Cloud-Hosts › Einstellungen:** zeigt bei der App-Domain, ob DNS-Eintrag und Wildcard-Zertifikat passen, und richtet sie ein (`GET /cloud/app-domain`, nur Betreiber).
- **Einstellungen › Server › Cloud-Kunden:** Übersicht, Filter, Ansicht übernehmen, Limits mit Grund überschreiben, sperren und entsperren, Einladung erneut senden.
- **Shop verbinden:** ein Klick eines Plattform-Administrators (Anmeldesitzung und frische Bestätigung) legt das Dienstkonto `shop` nur mit `cloud:manage` an und schreibt das Token direkt in das Secret `CON10ER_CLOUD_TOKEN` des Shop-Stacks. „Token erneuern“ ohne Ausfall: Das alte Token gilt bis zum ersten Aufruf mit dem neuen, höchstens 24 Stunden. Kein Werkzeug für Assistent oder MCP.
- **Startseite für Cloud-Kunden:** App wählen, Adresse prüfen, starten – mehr ist nicht nötig. Dazu Plan mit Nutzung, Sicherung mit „Stack zurücksetzen“ und „Alles herunterladen“, Team einladen und ein Planvergleich, wenn das Limit erreicht ist. Funktionen, die es in der CON10ER Cloud nicht gibt, sind ausgeblendet; mit Team und Business kommen eigene Hosts dazu.
- **Firmenanmeldung (SSO) je Cloud-Mandant:** Administratoren mit Plan Team oder Business richten unter Einstellungen › Mandant › Firmenanmeldung (SSO) eigene OIDC-Anbieter ein (Anleitung, Redirect-URL zum Kopieren, Verbindungstest, Gruppenzuordnung auf Rollen und Umgebungen des eigenen Mandanten). Anmeldung über den direkten Link `/sso/<kurzname>` oder „Mit Firmenkonto anmelden“ auf der Anmeldeseite; Anbieter von Mandanten erscheinen dort nie. Neue Konten entstehen nur im Mandanten und zählen zum Plan. Bestehende Konten werden nie über die E-Mail-Adresse verbunden. Diese Anbieter erreicht der Server nur über `https` an öffentlichen Adressen. Serverweite Anbieter und selbst betriebene Installationen verhalten sich wie bisher. API `/cloud/workspace/sso`, Migration 00078 (`identity_providers.tenant_id`, Name je Bereich eindeutig).
- **Audit-Log als CSV exportieren** (`GET /audit/export`, höchstens 50 000 Einträge des aktiven Mandanten); in CON10ER Cloud Teil des Plans Business.
- **Cloud-Hosts halten auch Störer aus:** Beim Stoppen hat ein Container höchstens 120 Sekunden, beim Anhalten durch CON10ER 30, danach beendet CON10ER ihn. Compose-Vorgänge laufen in einer fairen Warteschlange mit fester Obergrenze. Speicherplatz misst CON10ER je Host für sich und meldet dem Betreiber, wenn das scheitert. Die neueste erfolgreiche Sicherung eines Stacks verfällt nicht, solange es ihn gibt.
- **API:** `/cloud/tenants`, `/cloud/slug-available`, `/cloud/email-available`, `/cloud/workspace`, `/cloud/shop-link`, `/cloud/hosts`, `/cloud/settings`, `/stacks/{id}/cloud-backups`, Ziel `cloud` bei `/environments/{id}/stacks` und der App-Installation, Kopfzeile `Idempotency-Key`; Fehler `plan_limit` und `plan_feature` nennen Plan, Limit und Nutzung; neu sind `cloud_full`, `cloud_compose`, `cloud_not_supported`, `domain_reserved`, `domain_conflict`, `domain_public_suffix`, `storage_full` und `cloud_disk_low`. Warnungen und Hinweise an den Betreiber tragen neben dem Text einen Code mit Werten, die Oberfläche zeigt sie auf Deutsch und Englisch. `PATCH /cloud/tenants/{id}` nimmt auch `externalRef`, wenn ein neues Abo einen gekündigten Mandanten übernimmt (`external_ref_taken`). Berechtigung `cloud:manage` (nur Plattform), Audit-Aktionen `cloud.tenant.*`, `cloud.shop.*`, `audit.export`, Migrationen 00077 (`tenants.kind`, `cloud_tenants`, `cloud_idempotency`) und 00079 (Cloud-Hosts, Plätze, Sicherungen; `limit_hosts` wird `limit_stacks`) und 00080 (angehaltene Container). Das Feld `hold` am Stack sagt, warum CON10ER ihn angehalten hat (`cancelled`, `suspended`, `resuming`). Handbuch: „Erste Schritte in CON10ER Cloud“ und „Cloud-Kunden und Shop-Anbindung“.
- **Übersicht je Stack in der CON10ER Cloud:** Nach dem Start landest du nicht mehr in der Compose-Datei, sondern auf einer Übersicht mit Adresse und großem Knopf **App öffnen**. Er erscheint, sobald die App über ihre Adresse antwortet, vorher steht dort „Startet noch …“. API: `GET /stacks/{id}/entry`.
- **Vorprüfung der Cloud-Hosts** meldet als Hinweis, wenn Container kein IPv6 haben (BookStack, Paperless-ngx) oder keinen Zeitserver erreichen (Joplin). Dafür fragt der Test-Container `pool.ntp.org`.
- **Einladung in die CON10ER Cloud** mit eigenem Text statt „CON10ER Shop hat dich eingeladen“.
- **Weitere Adressen der Oberfläche** unter Domains › Eingang › Ändern (`managementNames` in `/ingress`): Namen, unter denen CON10ER neben der öffentlichen Adresse über CON10ER Edge erreichbar ist. Ändert sich `CON10ER_PUBLIC_URL`, bleibt der alte Name dort eingetragen.
- **Echte Adressen von IPv6-Besuchern:** `install.sh` hängt CON10ER bei neuen Installationen zusätzlich an ein eigenes Docker-Netz mit IPv6, wenn Docker es kann (ab Version 28). Bestehende Installationen stellt `--update --ipv6` um (CON10ER startet dabei neu, andere Container im bisherigen Netz laufen weiter); `--no-ipv6` lässt es weg. Kommen IPv6-Besucher nur mit der Adresse des Docker-Netzes an, steht unter Domains › Eingang ein Hinweis mit Link ins Handbuch.

### Sicherheit

- **Niemand übernimmt eine neue App vor dir.** 17 Apps des Katalogs zeigen nach dem ersten Start jedem ihre Einrichtung oder kommen mit einem bekannten Passwort, zum Beispiel Gitea, WordPress, Uptime Kuma, Immich, n8n, Audiobookshelf und BookStack. Mit einer öffentlichen Domain liegt ihre Adresse jetzt von Anfang an hinter der CON10ER-Anmeldung, in der CON10ER Cloud und auf eigenen Hosts. Nach der Einrichtung wählst du „Einrichtung fertig, für alle öffnen“ oder „Geschützt lassen“. Das gilt auch bei Domainwechsel, Import und über Assistent und API: Bis dahin lehnt CON10ER das Abschalten des Logins mit `app_setup_pending` ab. API `POST /stacks/{id}/entry/setup`, Audit-Aktionen `app.setup.*`, Migration 00081. Bestehende Installationen bleiben, wie sie sind.
- **Gelöschte Cloud-Kunden:** Firmenname und Kurzname verschwinden aus der Kundenliste und aus dem Löscheintrag im Audit-Log, dort steht eine neutrale Kennung. Ältere Audit-Einträge bleiben unverändert, weil sie über Prüfsummen verkettet sind. Am Backup-Ziel räumt CON10ER auch die Reste des Repositories weg, soweit das Ziel es zulässt.

### Geändert

- **Unbekannte Namen über CON10ER Edge:** Ist die öffentliche Adresse bekannt, erscheinen Oberfläche und API über Edge nur noch unter den Namen von CON10ER selbst (öffentliche Adresse, Namen des Server-Zertifikats, weitere Adressen) sowie unter IP-Adressen, `localhost` und Heimnetz-Namen. Jeder andere Name ohne Route zeigt eine neutrale Seite (404), ohne passendes Zertifikat lehnt Edge die TLS-Verbindung ab. Bisher zeigte jeder Name, der auf den Server zeigt, die Anmeldung von CON10ER; betroffen waren alle Server mit CON10ER Edge. Verbindungen der Agenten, Let’s Encrypt, Git-Webhooks über HTTPS, `/healthz` und `/readyz` gehen weiter unter jedem Namen, der direkte Port 8080 ist unverändert. Nutzt du CON10ER unter einem weiteren Namen, trage ihn unter Domains › Eingang ein.
- **Rate-Limit bei gemeinsamer Adresse:** Kommen IPv6-Besucher nur mit der Adresse des Docker-Netzes an, bekommen ihre lesenden Anfragen an Edge-Routen zusammen das Zehnfache des Limits, statt wie ein einzelner Besucher zu zählen. Anmeldungen und Anfragen mit Zugangsdaten behalten das normale Limit.
- Wechselt eine DNS-Zone den Anbieter, löscht CON10ER den hinterlegten API-Zugang. Bisher wurde das alte Token beim neuen Anbieter ausprobiert.
- Für Zertifikate mit Domain und Wildcard setzt CON10ER Edge beide DNS-01-Einträge, bevor Let’s Encrypt prüft. Bisher konnte die zweite Prüfung an einer zwischengespeicherten Antwort scheitern.

### Behoben

- **CON10ER Cloud:** Seiten, die es nur für eigene Hosts gibt, führen auf die Startseite statt ins Leere, Texte zu Hilfe, Tresor und Komplettsicherung kommen ohne Serverbegriffe aus. Im Nur-lesen-Zustand lässt sich die Komplettsicherung jetzt auch prüfen.
- **Stacks mit einem Container, der nur etwas vorbereitet und endet** (z. B. Vikunja, Docker Registry), stehen als „läuft“ statt dauerhaft als „teilweise“.
- **Handy:** Assistent, Tresor, Sitzungen, API-Tokens und Sicherheit sind nicht mehr breiter als der Bildschirm.
- **Fernsupport trennen:** Konnte die Datenbank das Ende einer Freigabe nicht speichern, meldete CON10ER trotzdem Erfolg, und der Server verband sich nach kurzer Zeit wieder mit dem Relay. Jetzt trennt CON10ER den Support immer sofort, sperrt die Freigabe auch über einen Neustart, sagt dir den Fehler (`remote_end_failed`) und versucht es selbst weiter. Das gilt auch beim Ablauf und beim Ausschalten des Fernsupports.
- Der Dateimanager legte hochgeladene Dateien auf Docker-Hosts mit `userns-remap` mit falschem Besitzer an, und Container konnten sie nicht ändern.
- Schlägt eine Sicherung oder Wiederherstellung fehl, stehen die Fehlerzeilen von `restic` im Server-Log.
- Zusatznamen (Aliasse) von Proxy-Hosts prüft CON10ER beim Speichern in derselben Transaktion. Zwei gleichzeitige Anfragen können denselben Namen nicht mehr doppelt vergeben.
- Die Server-Komplettsicherung enthält jetzt auch die Verknüpfungen von Konten mit Anmeldeanbietern (OIDC/LDAP). Bisher fehlten sie, und betroffene Personen mussten nach dem Einspielen neu verknüpft werden.
- **Komplettsicherung mit PostgreSQL:** Das Wiederherstellen eines ganzen Servers brach auf PostgreSQL immer mit „current transaction is aborted“ ab. Betroffen waren alle Versionen mit Server-Komplettsicherung bis 0.10.2, Server mit SQLite nicht. Die Sicherungsdateien sind in Ordnung und lassen sich jetzt einspielen. Beim Einspielen einzelner Mandanten führt eine fehlgeschlagene Prüfung auf PostgreSQL nicht mehr dazu, dass auch alle folgenden Einträge fehlen.
- Die Server-Wiederherstellung übernimmt jetzt auch die geänderte Standard-Scan-Richtlinie. Bisher blieb stillschweigend die Vorgabe des neuen Servers stehen.

## [0.10.2] – 2026-12-22

Sicherheitsversion. Betroffen sind alle Versionen bis 0.10.1, vor allem Server mit mehreren Mandanten oder mit Benutzern, denen nicht der ganze Server anvertraut ist. Keine Migration; bestehende Sitzungen bleiben gültig.

### Vor dem Update prüfen

- **Backup-Ziele:** Hosts, die ein Backup-Ziel eines **anderen Mandanten** benutzen, **sichern nach dem Update nicht mehr** (Meldung `backup_target_tenant`). Lege vorher im Mandanten des Hosts ein eigenes Ziel an und stelle die Richtlinien darauf um.
- **Git:** Repositories über 100 MiB (gepackt, ohne ältere Commits) oder 256 MiB (entpackt) lädt CON10ER nicht mehr. Lege die Compose-Dateien großer Repositories in ein eigenes. Ein Git-Anbieter im eigenen Netz braucht `CON10ER_GIT_ALLOW_PRIVATE=true` jetzt auch für Pull Requests.
- **`user:manage`:** Eigene Rollen und API-Tokens mit diesem Recht verwalten nur noch Konten, Rollen und Gruppen, deren Rechte sie alle selbst haben. Gib ihnen fehlende Rechte oder überlasse das einem Administrator.
- **`backup:full-import`:** Das Recht allein genügt nicht mehr, um Komplettsicherungen einzuspielen. Für jeden Eintrag braucht es das Recht, mit dem man ihn von Hand anlegt, etwa `vault:manage` für den Tresor. Ohne Recht zum Deployen oder mit Vier-Augen-Pflicht kommen Stacks nur als Entwurf zurück.
- **Zweite Nameserver** von Mandanten müssen öffentliche Adressen haben. Private Adressen gehen nur noch beim Betreiber (Mandant „default“).

### Sicherheit

- **Einspielen einer Komplettsicherung darf nie mehr als der Benutzer selbst.** Wer als Mandant Sicherungen einspielen durfte, konnte Backup-Ziele und Einstellungen anderer Mandanten berühren und Werte setzen, die die Oberfläche ablehnt. Jetzt bleibt alles im Zielmandanten, jeder Eintrag braucht das passende Recht und besteht dieselben Prüfungen wie von Hand; was nicht geht, steht mit Grund im Bericht. Audit-Einträge aus einer Datei sind als eingespielt gekennzeichnet. Ein Host benutzt nur noch Backup-Ziele seines eigenen Mandanten. Betroffen: Server mit mehreren Mandanten oder mit Benutzern, die das Recht `backup:full-import` haben, ohne Betreiber zu sein. Die Wiederherstellung eines ganzen Servers durch den Betreiber ist unverändert.
- **Einspielen füllt weder Platte noch Speicher.** Je Mandant bleiben drei Dateien offen, alle Mandanten zusammen belegen höchstens 20 GiB, 512 MiB der Platte bleiben frei. Hochgeladene Dateien eines Mandanten dürfen 128 MiB Konfiguration enthalten (ohne Daten); für den Betreiber und für Sicherungen dieses Servers gilt das nicht.
- **Git-Verbindungen werden beim Verbinden geprüft**, auch nach Weiterleitungen und bei SSH, ebenso die Schnittstelle des Git-Anbieters. Interne Adressen brauchen weiterhin `CON10ER_GIT_ALLOW_PRIVATE=true`; Metadaten-Adressen sind immer gesperrt. Repositories sind auf 100 MiB (gepackt) und 256 MiB (entpackt) begrenzt, wenige Abrufe laufen zugleich, und Fehlermeldungen wiederholen keine fremden Antworten. Betroffen: Server, auf denen nicht nur der Betreiber Git-Repositories einträgt.
- **Antworten von Hosts sind begrenzt**, damit ein manipulierter Host den Speicher des Servers nicht füllt. Logs, Archive, Images und Terminals laufen weiter als Strom ohne Grenze. Betroffen: Server mit Hosts, die andere betreiben.
- **Cookies der Anmeldung gehören über HTTPS fest zum Hostnamen** (`__Host-`), auch beim Routen-Login von Edge. Webseiten auf Nachbar-Domains können sie nicht mehr ersetzen. Bestehende Sitzungen bleiben gültig, HTTP im Heimnetz bleibt unverändert. Betroffen: Server, die fremde Apps unter derselben übergeordneten Domain ausliefern.
- **Benutzerverwaltung vergibt nur eigene Rechte.** Mit `user:manage` allein ließen sich Konten, Rollen und Gruppen mit mehr Rechten verwalten, als man selbst hat. Das ist jetzt gesperrt, auch für Einladungen, Passwörter, E-Mail-Adressen und API-Tokens. Betroffen: Installationen mit eigenen Rollen oder Tokens, die `user:manage` ohne volle Administratorrechte enthalten.
- **Kleinere Härtungen:** Falsche Einbinde-Tokens sperren nur noch die eigene Adresse statt aller Hosts; Agents erneuern ihr Zertifikat nur begrenzt oft; zweite Nameserver und der externe Scan „von diesem Server aus“ erreichen für Mandanten keine internen Adressen; häufige Versuche mit schon vergebenen Namen werden abgelehnt; Benachrichtigungsregeln lassen sich nur noch im eigenen Mandanten löschen.

### Behoben

- Wer mehrmals hintereinander „Passwort vergessen?“ nutzte, konnte zuletzt eine E-Mail mit einem schon ersetzten Link bekommen. Die E-Mails gehen jetzt in der Reihenfolge der Links raus.
- Komplettsicherungen von Stacks, deren Secrets mit dem Tresor verknüpft sind, lassen sich wieder einspielen.

## [0.10.1] – 2026-12-22

### Sicherheit

- **Compose-Dateien greifen nicht mehr auf den CON10ER-Server zu.** Compose läuft auf dem Server, nicht auf dem Ziel-Host. Wer einen Stack bearbeiten durfte, konnte deshalb über `env_file`, `label_file`, `extends` mit `file`, `include`, `build` oder ein seccomp-Profil Dateien des Servers einlesen, mit `provider` dort ein Programm starten und mit einem Secret namens `DOCKER_HOST` eine andere Docker-Verbindung wählen. Bei Swarm galt das auch für `configs` und `secrets` mit `file`. CON10ER prüft jetzt jede Datei, bevor Compose startet. Lokale Pfade sind nur noch im Verzeichnis des Stacks erlaubt, ohne Variablen im Pfad; `include`, `extends` mit `file` und `provider` sind gesperrt. Betroffen sind alle Versionen bis 0.10.0, besonders Server mit mehreren Mandanten oder mit Benutzern, denen nicht der ganze Server anvertraut ist.

## [0.10.0] – 2026-12-21

### Geändert

- **Anmeldung mit E-Mail-Adresse:** Die E-Mail-Adresse ist der Anmeldename, einen eigenen Benutzernamen gibt es in der Oberfläche nicht mehr. Die Anmeldeseite fragt nach „E-Mail-Adresse“ und Passwort (Groß-/Kleinschreibung egal); die Fehlermeldung „E-Mail-Adresse oder Passwort ist falsch“ verrät nicht, ob es die Adresse gibt, und die Antwort dauert gleich lang. Sperre nach Fehlversuchen und Ratenbegrenzung wirken weiter. OIDC/LDAP, Passkeys und der zweite Faktor bleiben unverändert.
- **Übergang:** Der alte Benutzername gilt im selben Feld noch 90 Tage nach dem Update (Zeitpunkt in der Einstellung `auth.email_login_since`, Migration 00075). Konten ohne Adresse und Konten, deren Adresse ein anderes Konto ebenfalls hat, melden sich ohne Frist mit dem Benutzernamen an, bis ein Admin bzw. die Person eine eindeutige Adresse einträgt; nichts wird zusammengelegt. Adressen sind pro Server eindeutig.
- **Benutzer anlegen** nur noch mit E-Mail-Adresse, Anzeigename, Mandant und Rolle: „Einladung per E-Mail senden“ (Link 7 Tage, einmal, bestätigt die Adresse) oder „Passwort jetzt festlegen“ mit „beim ersten Anmelden ändern“. Die Benutzerliste zeigt die Spalte „E-Mail-Adresse · Anmeldung“ (bestätigt, Einladung offen/abgelaufen, E-Mail fehlt, doppelt) mit Suche, Filtern und Hinweisleiste. Ersteinrichtung, „Passwort vergessen?“, Mandanten-Admins anlegen und Benutzerauswahlen nutzen die E-Mail-Adresse.
- **E-Mail-Adresse ändern** (Profil & E-Mail) verlangt das Passwort und, falls eingerichtet, den zweiten Faktor; die neue Adresse gilt erst nach dem Bestätigungslink, danach werden andere Sitzungen abgemeldet. Die alte Adresse bekommt einen Link „Das war ich nicht“ (7 Tage), der die Änderung zurücknimmt und alle Sitzungen beendet.
- **Audit-Log:** Akteure erscheinen mit ihrer E-Mail-Adresse; neue Aktionen `user.invite.resend`, `user.invite.accept`, `user.email.revert`. Der KI-Assistent sieht Adressen weder in Benutzerlisten noch im Audit-Log.

### Hinzugefügt

- **Kubernetes-Prüfung** (Scanner-Modul `kubernetes`): prüft Kubernetes-Cluster nur lesend über den vorhandenen Zugang der Umgebung – RBAC (cluster-admin für eigene Konten, Platzhalter, Rollen mit Secret-Zugriff, Rechte des default-Dienstkontos, automatisch eingebundene Tokens), Pod-Sicherheit (privilegiert, hostNetwork/hostPID/hostIPC, hostPath, root, allowPrivilegeEscalation, Capabilities, readOnlyRootFilesystem), Namespaces ohne NetworkPolicy, LoadBalancer/NodePort, fehlende Requests/Limits, `latest` und fehlender Digest, Secrets als Klartext in `env`. Jeder Befund nennt Objekt, Begründung und Korrektur – als Manifest (z. B. NetworkPolicy „default-deny“) über „Manifest anwenden“ mit Probelauf, oder als YAML-Änderung. Von Hand, nach Zeitplan und auf Wunsch nach jedem Manifest; eine Prüfung eines Clusters ist ein Scan. Neuer Reiter Schwachstellen › Kubernetes, Ausnahmen je Cluster und Objekt, Werkzeuge `scan_k8s` und `k8s_fix_suggestion`.
- **Externer Scan** (Scanner-Modul `external`): prüft die Domains des Mandanten von außen – TLS-Versionen und schwache Cipher, Zertifikat (Kette, Ablauf, Name, OCSP-Stapling), 16 TCP-Ports (Docker-API, Datenbanken und Metriken kritisch), Sicherheits-Header, Umleitung auf HTTPS, Server-Banner – mit Note A+ bis F nach festem Raster. Geprüft werden nur Domains, die CON10ER verwaltet (Proxy-Hosts, Stack-Domains), oder die per TXT-Eintrag `_con10er-verify.<domain>` bestätigt sind. Standardmäßig prüft der CON10ER-Prüfdienst im Internet (Lizenzschlüssel als Bearer-Token, `CON10ER_EXTERNAL_SCAN_URL`, Vertrag in `docs/externer-scan-api.md`); der Betreiber kann „von diesem Server aus (nicht von außen)“ wählen. Eine Domain-Prüfung ist ein Scan; wöchentliche Prüfung je Domain; Warnungen bei Zertifikatsablauf (< 14 Tage, abgelaufen) und schlechterer Note in den Benachrichtigungen (`scan.external.certificate`, `scan.external.grade`). Neuer Reiter Schwachstellen › Extern, Werkzeuge `scan_external` und `get_external_scan`.
- **Lizenz:** Features `scan_k8s`/`scan_k8s_quota` und `scan_external`/`scan_external_quota`, Add-ons `con10er-scan-k8s` (Schlüssel `CNSK-…`, Paket 25 Prüfungen) und `con10er-scan-external` (`CNSE-…`, Paket 50 Domain-Prüfungen). Einstellungen › Server › Scanner-Module zeigt alle sechs Module mit Preisen je Mandant und der Wahl, woher der Externe Scan prüft.
- **API:** `GET /scan-modules/kubernetes/rules`, `GET/PUT /scan-modules/kubernetes/settings`, `/external-scan` (Domains, Bestätigung, Prüfungen, Berichte); Migration 00076 (`external_domains`, `external_scan_runs`). Paket `internal/extscan` ohne Server-Abhängigkeiten für den Prüfdienst.
- Einmaliger Hinweis für Plattform-Admins nach dem Update: Konten bereit, ohne Adresse, mit gleicher Adresse, SSO nicht betroffen; Adressen lassen sich dort ergänzen.
- **API:** `POST /auth/login` nimmt `email` (das Feld `username` alter Clients gilt weiter), `POST /users` und `POST /auth/setup` brauchen keinen `username` mehr (`invite`, `passwordChangeRequired`), neue Felder am Benutzer (`loginName`, `usernameLogin`, `usernameLoginUntil`, `emailShared`, `passwordSet`, `inviteExpiresAt`, `passwordChangeRequired`), neue Endpunkte `POST /users/{userId}/invitation`, `GET /auth/email-login`, `DELETE /auth/email-login/notice`, `POST /auth/email/revert`. Mit gesetzter Passwortänderung antworten Endpunkte außerhalb des eigenen Kontos mit `password_change_required`.

### Behoben

- Handbuch Scanner-Module: Paketgrößen korrigiert (100 Scans, beim Host-Check 50 Scans, 12 Monate).

## [0.9.0] – 2026-12-20

### Hinzugefügt

- **Scanner-Module:** Neben dem Schwachstellen-Scan der Images (immer dabei) gibt es vier zubuchbare Prüfungen. **Secret-Scan** findet Passwörter, Tokens und private Schlüssel in compose.yaml, .env und Image-Ebenen (Trivy) und speichert davon nur Anfang, Ende und Länge; „In Tresor verschieben“ legt ein Secret des Stacks an und ersetzt die Zeile durch `${NAME}`. **Konfigurations-Prüfung** prüft Compose-Stacks bei jedem Deploy (privilegiert, Docker-Socket, gefährliche Capabilities, root, fehlende Limits, Ports auf 0.0.0.0, latest, Host-Netzwerk/-PID, Healthcheck, schreibbares Dateisystem, Secrets in der Umgebung). **Host-Check** prüft Docker-Hosts nach dem CIS Docker Benchmark 1.6 (eigene Umsetzung: Docker-API plus kurzlebiger, nur lesender Prüf-Container), mit Ergebnis in Prozent und Korrekturen als daemon.json-Zeilen. **SBOM & Lizenzen** listet die Pakete der Images (Trivy) mit Lizenzübersicht und Hinweisen zu AGPL, SSPL, RSAL, BUSL; Export als SPDX 2.3 und CycloneDX 1.6. Kubernetes-Prüfung und Externer Scan sind angekündigt.
- **Lizenz und Kontingent:** Lizenzwerte `scan_secrets`, `scan_config`, `scan_host_cis`, `scan_sbom` und `…_quota` (−1 Pauschale, sonst Scans der Pakete, 12 Monate). CON10ER zählt jeden Scan (Migration 00074), meldet 80 % und 100 % (`scan.module.quota`); bei leerem Kontingent laufen Prüfungen beim Deploy bis +10 % weiter, danach mit „nicht geprüft“ (`scan.module.unchecked`) – oder blockiert mit „Ohne Prüfung nicht deployen“ in der Scan-Richtlinie.
- **Scanner-Module als Add-ons:** Jedes Modul gibt es auch einzeln als Add-on-Lizenz von ACTIV.8 (`con10er-scan-secrets`, `-scan-config`, `-scan-host`, `-scan-sbom`; Schlüssel `CNSS`/`CNSC`/`CNSH`/`CNSB`, Pakete mit Kontingent, Pauschale oder Freigabe). Ein Modul ist frei, wenn die CON10ER-Lizenz `scan_<x>` trägt **oder** ein gültiges Add-on vorliegt; das Kontingent kommt aus `scan_<x>_quota` bzw. dem Wert `quota` des Add-ons (mehrere Pakete zählen zusammen, −1 unbegrenzt). CON10ER schickt die Add-on-Schlüssel bei jeder Online-Prüfung als `plugin_keys` mit, prüft jedes Plugin-Token (`kind: plugin`, `pid` = Add-on, Fingerprint, Ablauf) und nimmt Module nur daraus; ohne Verbindung gilt ein Add-on wie die Lizenz bis zum Ablauf des Tokens plus 14 Tage Kulanz. Neu unter **Einstellungen › Server › Scanner-Module**: Kasten „Add-on-Lizenzen“ zum Eintragen und Entfernen der Schlüssel (mit Herkunft, Status, Kontingent, Laufzeit), Hinweis „Add-on“ an den Modulkarten; API `POST /scan-modules/admin/addon-keys`, `DELETE /scan-modules/admin/addon-keys/{keyId}`, Felder `addons`, `addonKeysAvailable` und `source`; Audit-Einträge `license.addon.add` und `license.addon.remove`. Entfernen der Lizenz gibt auch die Add-on-Schlüssel frei.
- **Schwachstellen** mit Reitern Übersicht (Handlungsbedarf über alle Scanner, „Zuerst angehen“, Scanner des Mandanten mit Preisen), Images, Secrets, Konfiguration, Host, SBOM & Lizenzen und Richtlinien & Ausnahmen; nicht gebuchte Module zeigen, was sie können, und führen zum Shop (Betreiber) oder zur Buchung beim Betreiber (Mandant). „Jetzt scannen“ nennt den Preis vor jedem kostenpflichtigen Scan; Berichte als Markdown, JSON, CSV und SARIF.
- **Einstellungen › Server › Scanner-Module:** Lizenzstand je Modul, Preise je Mandant (kostenlos, Pauschale, pro Scan, kein Zugriff), Vorlage für neue Mandanten, Verhalten bei leerem Kontingent, Verbrauch je Monat und Export der Abrechnung als CSV/JSON (CON10ER zieht kein Geld ein). Der eigene Mandant nutzt alle Module der Lizenz kostenlos. Die Scanner-Auswahl des Servers ist ein Reiter dieser Seite.
- **Einstellungen › Mandant › Scanner** (vorher „Schwachstellen-Scans“) mit den Reitern Module (Buchen mit Bestätigung, Kündigen zum Monatsende, Obergrenze für Module pro Scan, neues Recht `scan:book`), Scanner-Auswahl und Zeitplan.
- **Deploy-Richtlinie:** Aktionen je Regel der Konfigurations-Prüfung, eine Aktion für Secrets in Stack-Dateien, „Ohne Prüfung nicht deployen“. Ausnahmen gibt es jetzt auch für Module (Regel in einem Stack, Prüfung auf einem Host, Fehlalarm eines Secrets); sie gelten je Stack bzw. Host und dürfen auch Personen mit `scan:run` auf dem Host setzen.
- **Stack-Seite:** Reiter „Prüfung“ mit Konfigurations-Prüfung und Secret-Scan des Stacks.
- **KI-Assistent:** Werkzeuge `scan_secrets`, `scan_config`, `scan_host`, `scan_sbom` (Preis im Plan, die Nachprüfung direkt nach einer Korrektur ist kostenlos), `get_scan_modules`, `get_scan_overview`, `list_module_findings`, `get_module_run`, `list_sbom_packages` und `secret_to_vault`. Ausnahmen und Fehlalarme der Module legt der Assistent nie an.
- **API:** Endpunkte unter `/scan-modules` (Status, Angebot, Scans, Befunde, SBOM, Export, Buchung, Betreiber, Abrechnung), Job-Typ `module_scan`.
- **Handbuch:** neue Artikel Scanner-Module, Secret-Scan, Konfigurations-Prüfung, Host-Check und SBOM & Lizenzen; Richtlinien, Ausnahmen und Scanner-Wahl ergänzt.

### Behoben

- Stack-Vorschau (Probelauf vor dem Deploy): Bei einem neuen Image-Tag schlug der Probelauf mit „No such image“ fehl, obwohl das Image existiert. `docker compose up --dry-run` lädt Images nur zum Schein und findet sie danach nicht. Der Probelauf lädt die Images jetzt vorher wirklich (`docker compose pull --ignore-buildable`, mit denselben Registry-Anmeldungen wie der Deploy); ein nicht vorhandener Tag fällt dabei mit der Meldung der Registry auf.
- **`/readyz` nach einem Neustart mit CON10ER Edge:** Die erste Runde von Edge galt auch dann als fertig, wenn sie die Projekt-Netzwerke gar nicht verbinden konnte – weil die Docker-Engine zum eigenen Container oder zu den Containern der Stacks noch nicht antwortete (dann wurde das Netzwerk eines Ziels nur als `<Projekt>_default` geraten und ein Dienst in einem anderen Netzwerk wie ein verschwundenes Netzwerk behandelt), weil eine Verbindung mit einem vorübergehenden Fehler scheiterte oder weil die Datenbank nicht antwortete. `/readyz` meldete dann „ok“, obwohl Routen ihr Netzwerk erst später bekamen. Jetzt macht nur eine vollständige Runde den Server bereit; eine unvollständige erste Runde wird alle 0,4 s wiederholt statt erst nach dem Intervall, weiterhin höchstens 60 s lang. Ein Netzwerk, das sich endgültig nicht verbinden lässt (z. B. gelöscht), hält die Bereitschaft weiterhin nicht auf. Eine Runde, die den Eingang nicht aus der Datenbank lesen kann, stoppt Edge außerdem nicht mehr und markiert die Routen nicht mehr als „übersprungen“; ohne Hosts oder Mandanten-Adressen aus der Datenbank wendet sie keine (leere) Routentabelle mehr an.

## [0.8.1] – 2026-12-19

### Hinzugefügt

- **Stack-Gruppen:** Zusammengehörige Stacks – auch nicht verwaltete Compose-Projekte wie „CON10ER selbst“ – lassen sich einer Gruppe zuordnen, z. B. `con10er`, `con10er-relay` und `con10er-shop` als „CON10ER-Plattform“ (in der Stack-Liste über **Gruppe** › **Zu Gruppe hinzufügen…**, mit Vorschlägen vorhandener Gruppen). Die Gruppierung ist nur eine Anzeige: Stacks bleiben getrennte Projekte, Deploys, Dashboard-Zahlen und Lizenzgrenzen ändern sich nicht.
- Die Stack-Liste gliedert sich nach Gruppen: Kopfzeile mit Name, Anzahl und Gesamtstatus (der schlechteste Zustand zählt, z. B. „1 Fehler“ oder „alle laufen“), zuklappbar (pro Konto gemerkt), Stacks ohne Gruppe unter „Ohne Gruppe“, Filter „Gruppe: …“, Umbenennen und Auflösen über das Menü der Kopfzeile. Eine Gruppe gilt für den Mandanten und kann Stacks mehrerer Hosts enthalten.
- Container-Liste: **Gruppieren: Gruppe** zeigt Gruppe › Stack › Container (Voreinstellung bleibt „Stack“, die Wahl wird gemerkt). Im Stack steht die Gruppe als Chip, der zur gefilterten Stack-Liste führt.
- API und Assistent: `GET /stack-groups`, `PUT`/`DELETE /environments/{envId}/compose-projects/{project}/group`, `PATCH`/`DELETE /stack-groups/{groupId}` (lesen mit `stack:read`, ändern mit `stack:write`), Audit-Einträge `stack.group.set`, `stack.group.clear`, `stack.group.rename`, `stack.group.delete`, Werkzeuge `list_stack_groups`, `stack_group_set`, `stack_group_clear`, `stack_group_rename`, `stack_group_delete`. Datenbank-Migration 00073.
- **Bestehende Routen übernehmen:** Hat ein Stack schon Routen, die nicht über seinen Domains-Tab entstanden sind (Domains › Routen oder Routen-API), zeigt der Tab **Domains** sie als aktuellen Stand (Hostname, Zusatznamen, Ziel, DNS, Zertifikat) mit vorausgefüllter Domain. **Bestehende Route übernehmen** speichert daraus die Domain-Entscheidung, ohne Routen, Zertifikate oder compose.yaml zu ändern; Anwenden baut danach genau dieselben Routen. Eine andere Domain löst eine Warnung aus. Endpunkt `POST /stacks/{stackId}/domains/adopt`, Audit-Eintrag `stack.domain.adopt`, Werkzeug `domains_adopt`.
- **Handbuch:** neuer Artikel „Stack-Gruppen“; „Einem Projekt eine Domain geben“ um „Bestehende Routen übernehmen“ ergänzt.

### Geändert

- **Stack-Liste unter 1536 px:** Die Revision steht unter „Deployt“ statt in einer eigenen Spalte, lange Domains werden gekürzt (voller Name im Tooltip), Gruppen-Menü und Aktion dürfen umbrechen – die Tabelle passt bei 1440 × 900 ohne seitliches Scrollen.

### Behoben

- **Domain-Spalte der Stack-Liste:** Sie zeigte „Domain zuweisen“, obwohl Routen auf den Stack zeigten, wenn diese nicht über den Domain-Assistenten angelegt waren (z. B. `support.con10er.com` mit Zusatznamen für `con10er-relay`). Die Spalte zeigt jetzt jede Route, deren Ziel das Projekt ist, gleich welcher Herkunft, mit der Zahl weiterer Hostnamen (z. B. „support.con10er.com +5“); „Domain zuweisen“ erscheint nur noch ohne Routen. Auch im Stack fehlt dann der Hinweis „Domain-Vorschlag nicht übernommen“ und das Angebot „Domains einrichten“ nach dem ersten Deploy.
- Erneutes Anwenden einer Domain setzte Einstellungen einer Route zurück, die der Domain-Assistent nicht verwaltet (HTTPS-Weiterleitung, HSTS, Upload-Grenze, WAF, Login-Art und -Gruppen, Rate-Limit, TLS-Modus von HTTP-Routen, Backend-HTTPS); sie bleiben jetzt erhalten.
- **Seiten neben der Assistenten-Leiste:** Mit offener Leiste werden Karten und Tabellen nicht mehr gequetscht oder abgeschnitten. Die Seiten richten ihre Spalten nach der Breite des Inhaltsbereichs statt nach der Fensterbreite (Container-Abfragen) und verhalten sich neben der Leiste wie in einem schmaleren Fenster; die Einstellungs-Navigation wird dann zur Auswahl über der Seite. Die Leiste schiebt die Seite nur, solange ihr 760 px bleiben – sonst wird sie bis 360 px schmaler oder legt sich über die Seite; die gewählte Breite bleibt gemerkt. Breite Tabellen scrollen seitlich mit einem Schatten am Rand, abgeschnittene Texte zeigen den vollen Text als Tooltip. Im Chat erscheinen Markdown-Tabellen, Aufgabenlisten, Überschriften und Codeblöcke formatiert statt als Rohtext (Tabellen scrollen in der Antwort, HTML bleibt Text).
- **KI-Assistent › Verbindung des Mandanten:** Der eigene Modellanbieter wird jetzt wie die KI-Anbindung des Servers eingerichtet – erst den Anbieter wählen (Basis-URL vorgegeben, bei „Eigener oder kompatibler Anbieter“ frei), dann den API-Schlüssel, dann das Modell aus der Liste des Anbieters („Modelle laden“/„Neu laden“, „Anderes Modell eintragen …“ für freie Eingabe). Beide Seiten nutzen dasselbe Formular. Die Liste fragt der neue Endpunkt `POST /assistant/provider/models` (`assistant:manage`) nur mit dem eingegebenen oder gespeicherten Schlüssel des Mandanten ab, nie mit dem Zugang des Betreibers.
- **Kein Ausfüllen durch den Browser in Einstellungen:** Chrome und Edge setzten den Anmeldenamen in „Modell“ und das gespeicherte Passwort in „API-Schlüssel“ ein. Schlüssel, Tokens und Passwörter von Diensten (KI-Anbindung, SMTP, Backup-Ziele, Passphrase der Komplettsicherung, DNS, GateControl, Kubernetes, Identitätsanbieter, Benachrichtigungen, Tresor) sind jetzt als neue Passwörter mit eigenem Namen markiert, die Felder daneben mit `autocomplete="off"`, und tragen die Ignorier-Markierungen der gängigen Passwort-Manager.

## [0.8.0] – 2026-12-19

### Hinzugefügt

- **KI-Assistent auf jeder Seite:** Der Knopf „Assistent“ oben öffnet rechts eine Seitenleiste (440 px, 360–720 px verstellbar und je Person gemerkt, unter 1280 px über der Seite, einklappbar, Vollbild unter /assistant). Eine Unterhaltung je Person bleibt über alle Seiten erhalten; die Leiste passt genau in die Fensterhöhe und scrollt in sich. Die Handbuch-Hilfe der Seiten liegt als Reiter „Hilfe“ in derselben Leiste.
- **Kontext der Seite:** Jede Nachricht nimmt mit, was du gerade ansiehst (z. B. „Stack nextcloud · compose.yaml“, „Domains · Übersicht“), als Chip mit × entfernbar; dazu passende Vorschläge je Seitenart. Der Kontext wird mit der Nachricht gespeichert (Migration 00070) und gibt keine zusätzlichen Rechte.
- **Pläne in der Leiste:** Compose-Änderungen Zeile für Zeile mit Zeilennummern, Fakten zu Domain-Routen (Adresse, Zieldienst, Port), Schritte zum Ankreuzen, „Ablehnen“, „Anpassen“ (die nächste Nachricht ersetzt den Plan) und „Ausführen“.
- **Gefährliche Schritte** des Assistenten (Stack mit Volumes löschen, Volume entfernen, Wiederherstellen, Host entfernen) laufen nur mit eingetipptem Namen; der Server prüft ihn noch einmal (`confirmations`, Fehler `confirmation_required`).
- **Mitverfolgen:** Laufende Pläne zeigen jeden Schritt live; „Nach diesem Schritt anhalten“ (`POST /approvals/{id}/pause`) lässt die übrigen Schritte als neue Anfrage stehen. Die betroffene Seite lädt neu und markiert Änderungen (Compose-Zeilen, gesetzte Secrets, neue Domain-Routen), „Zeig mir“ öffnet sie. Danach „Geändert durch den Assistenten · Rückgängig“: Compose-Änderungen gehen auf die vorherige Revision zurück (`POST /approvals/{id}/undo`), nur solange sich der Stack seitdem nicht geändert hat.
- **Tresor im Assistenten:** Der eingebaute Assistent liest Tresor-Einträge (`vault_read`, der Wert bleibt verdeckt) und speichert Werte (`vault_entry_create`, `vault_entry_set_value`, `stack_secret_set` mit Tresor-Eintrag oder `"$generate"`), löscht aber nie – gesperrt im Werkzeug, im Plan und im API-Handler. Werte stehen in Chat, Plan und Audit-Log als ••••; die Quelle eines Secret-Werts (Tresor, zufällig erzeugt, selbst eingegeben) lässt sich beim Ausführen wechseln, versiegelte Werte zeigt das Auge mit `stack:secrets.read` an (`POST /approvals/{id}/steps/{n}/secret`, protokolliert).
- **Audit-Log:** Aktionen des Assistenten zeigen „durch Assistent, freigegeben von …“.
- **Handbuch:** neuer Artikel „Der Assistent auf jeder Seite“ (Seitenleiste, Kontext, Pläne, Mitverfolgen, Rückgängig, Tresor-Regeln); Freigaben, Chat, Überblick und Tresor ergänzt.
- **Hersteller-Assistent im Fernsupport:** Die Support-Person hat im Fernsupport die Seitenleiste des Assistenten – den Assistenten des Herstellers. Jede Modellrunde geht über den Shop (`POST /api/remote-assist/v1/messages` mit einem `assist`-Token, das der Shop zusammen mit dem Verbindungs-Token signiert, das Relay durchreicht und die Installation prüft: gleiche Person und gleicher Code, nie länger als die Freigabe); Anbieter, Schlüssel und Kosten bleiben beim Hersteller. Die Werkzeuge laufen in der Installation mit genau den Rechten der Freigabe (Mandanten, Umfang) ∩ Rolle Assistent. Mit „Ändern erlauben“ entscheidet die Support-Person die Pläne (ohne Vier-Augen-Prinzip; nur ihre Ansicht sieht sie, Migration 00071), mit „Nur ansehen“ werden Pläne zu Vorschlägen, die niemand ausführen kann („Ändern anfragen“ schickt dem Kunden eine Notiz). Leiste „Hersteller-Assistent · handelt als … (CON10ER-Support) · gleiche Rechte wie der Fernsupport“, Karte „KI-Assistent · Hersteller“ in der Seitenleiste. Beim Kunden stehen die Änderungen wie jede andere Änderung des Fernsupports im Live-Protokoll und im Audit-Log; Chat, Werkzeugaufrufe und Freigaben des Assistenten erscheinen dort nicht und lösen keine Benachrichtigung aus. Ohne Assistent im Shop sagt die Leiste es nur der Support-Person. Unterhaltungen der Support-Person liegen nur im Speicher. `con10er-relay sign -scope assist` signiert Test-Tokens.
- **Anbieter-Zugang für Mandanten freigeben:** Unter Einstellungen › Server › KI-Anbindung legt der Betreiber je Mandant fest, ob er den Betreiber-Schlüssel nutzt, mit Monatslimit in Euro und dem Verbrauch des Monats (Tokens aus den Antworten des Anbieters mal einstellbarer Preise je 1000 Eingabe- und Ausgabe-Tokens, Migration 00072); dazu die Vorgabe für neue Mandanten. Am Limit pausiert der Assistent für den Mandanten bis Monatsende; bei 80 % und 100 % bekommt der Betreiber eine Nachricht (`assistant.share.limit`). Endpunkte `GET/PUT /assistant/sharing`.
- **Eigener Modellanbieter des Mandanten:** Einstellungen › Mandant › KI-Assistent › Verbindung zeigt „Eingerichtet“ und nimmt optional Basis-URL, Modell und Schlüssel eines eigenen Anbieters (hat Vorrang; `GET/PUT /assistant/provider`, `POST /assistant/provider/test`).
- **Tresor im Fernsupport:** Mit „Ändern erlauben“ legt die Support-Person – in der Oberfläche und über den Hersteller-Assistenten – Tresor-Einträge der Arten Token, Benutzer/Passwort und Secret an, speichert neue Werte (nur Wert, Benutzername, Beschreibung) und verknüpft Stack-Secrets mit Einträgen; mit „Nur ansehen“ sieht sie nur Namen, Zweck und Verwendung. Werte im Klartext sieht sie nie, Git- und Registry-Zugänge, Ziele und KI-Nutzung bleiben beim Kunden, und gelöscht wird im Fernsupport nie (`remote_vault_delete` im API-Handler, im Werkzeug und in Plänen). Jede Änderung steht im Audit-Log des Kunden als „Hersteller-Support (Name)“.
- **Handbuch:** neue Artikel „Verbindung des Assistenten“ und „Anbieter-Zugang für Mandanten freigeben“; Fernsupport um den Assistenten des Supports ergänzt. docs/fernsupport.md beschreibt Assist-Token und Endpunkte des Shops.

### Geändert

- **„Plan freigeben“ und „Alle freigeben“ heißen jetzt „Ausführen“**, „Nur Schritt … freigeben“ heißt „Nur Schritt … ausführen“.
- Intern sind das Ausführen der Werkzeuge (für eine handelnde Person) und der Aufruf des Sprachmodells getrennt; welcher Modell-Anbieter gilt, entscheidet eine Stelle (eigener Schlüssel des Mandanten vor dem freigegebenen Schlüssel des Betreibers). Grundlage für den Assistenten im Fernsupport.
- **Audit-Log:** Aktionen des Fernsupports zeigen den Namen der Support-Person mit „CON10ER-Support · Fernsupport“.

### Behoben

- **Start mit CON10ER Edge:** Der CON10ER-Container verbindet sich jetzt beim Start mit allen Netzwerken der Stacks, in die Routen führen (z. B. `con10er-shop_default`), bevor Edge lauscht und Routen ausliefert – nicht mehr erst beim ersten Aufruf einer Route. Bisher schlugen Aufrufe in Stacks nach einem Update bis zu gut einer Minute fehl (curl 56), obwohl `/readyz` schon `ok` meldete, und das spätere Verbinden ließ Docker die Port-Weiterleitungen für 80/443/8080 kurz neu starten („connection refused“). `/readyz` meldet `ok` jetzt erst nach der ersten Runde von Edge (höchstens 60 Sekunden; bis dahin `edge starting`). Verbunden werden nur fehlende Netzwerke, getrennt wird nichts; ein Netzwerk, das sich nicht verbinden lässt, steht mit Namen im Log und als Problem an der Route.
- **Seitenleiste bei 1440 × 900:** Die Einträge der Navigation werden nicht mehr abgeschnitten oder verdeckt („Schwachstellen“ hinter „Einstellungen“). Auf niedrigen Bildschirmen rückt die Liste enger zusammen; reicht der Platz nicht (z. B. im Rahmen des Fernsupports), scrollt sie in der Seitenleiste mit schmalem Scrollbalken, und ein Knopf unter der Liste zeigt, dass weitere Einträge folgen.

## [0.7.2] – 2026-12-19

### Hinzugefügt

- **Export von Scan-Ergebnissen:** Auf der Ergebnisseite eines Schwachstellen-Scans exportiert „Exportieren“ die Befunde als Markdown (für Entwickler und KI-Assistenten: Eckdaten, Zusammenfassung, „Was zu tun ist“ je Paket mit Befehl, alle Befunde), JSON (stabiles Schema `con10er.scan-export/v1`), CSV und SARIF 2.1.0 (GitHub Code Scanning). Wahlweise alle oder nur die gefilterten Befunde; Dateiname nach Image und Scan-Datum, z. B. `con10er-0.7.1-scan-2026-12-19.md`. „Für KI kopieren“ legt den Markdown-Bericht in die Zwischenablage. Neuer Endpunkt `GET /scans/{scanId}/export`, Audit-Eintrag `scan.export`, Assistenten-Werkzeug `export_scan_report`.
- **Ort im Image:** Befunde zeigen, in welcher Datei ein Paket steckt (z. B. `/usr/local/bin/docker-compose` für ein Go-Modul), auf der Ergebnisseite und in allen Exporten.
- **Scanner wählbar:** Der Betreiber legt unter Einstellungen › Server › Schwachstellen-Scans den Standard-Scanner (Grype oder Trivy) fest und kann Mandanten eine eigene Wahl erlauben (Einstellungen › Mandant › Schwachstellen-Scans). Beim Scannen eines Images fragt ein Dialog optional nach dem Scanner. Es gilt die genaueste Angabe: Scan, Host, Mandant, Server, `CON10ER_SCANNER`. Neue Endpunkte `/settings/scanning` und `/settings/scanning/tenant`, Audit-Einträge `settings.scanning.update` und `tenant.scanning.update`.
- **Handbuch:** neue Artikel „So funktioniert ein Schwachstellen-Scan“ (Paketinventar, Datenbanken, Abgleich, Schweregrad, Grenzen, was auf dem Host passiert, kontaktierte Server, Beispiel mit einem Go-Binary), „Grype oder Trivy“ und „Ergebnisse lesen, exportieren und beheben“; Glossar um SBOM und CVSS ergänzt.

### Geändert

- **Backups:** Die Reiter Ziele, Richtlinien, Snapshots und Komplettsicherung stehen jetzt immer an derselben Stelle direkt unter der Überschrift; der Hinweis „neu“ am Reiter Komplettsicherung entfällt.

### Behoben

- Der Scanner-Hinweis im Dialog „Host bearbeiten“ nannte als Standard nur `CON10ER_SCANNER`; er beschreibt jetzt die Wahl von Mandant bzw. Server.
- Release-Binaries (`con10er-server`, `con10er-agent`) wurden in der Release-Pipeline mit Go 1.26.0 gebaut, weil `setup-go` nur die `go`-Direktive kannte; jetzt mit der festgelegten Toolchain.

### Sicherheit

- **Alle 11 Befunde im Image 0.7.1 behoben** (Grype; Trivy meldete 19): Docker Compose wird jetzt aus den Quellen von v5.8.1 mit gepatchter Go-Toolchain, `golang.org/x/net` v0.64.0 und OpenTelemetry v1.47.0 gebaut (das offizielle Binary enthielt go1.27.4, x/net v0.60.0 und OpenTelemetry v1.46.0). Der CON10ER-Server nutzt `golang.org/x/net` v0.64.0.
- **Go-Toolchain fest auf go1.26.12:** `toolchain`-Direktive in `go.mod`, Build-Images `golang:1.26.12-bookworm` mit `GOTOOLCHAIN=local`; CI und Release-Binaries bauen damit ebenfalls mit 1.26.12.
- Laufzeit-Basis der Images jetzt `gcr.io/distroless/static-debian13` (Debian 12 meldete offene Debian-LTS-Hinweise für `tzdata` und `ca-certificates`); docker-CLI fest auf `docker:29.10.2-cli`.

## [0.7.1] – 2026-12-19

### Behoben

- **Edge-Rate-Limit zählt keine statischen Dateien mehr:** `GET`- und `HEAD`-Anfragen auf Skripte, Stylesheets, Schriften, Bilder, Symbole und Manifeste (`.js`, `.css`, `.woff2`, `.png`, `.svg`, `.ico`, `.webmanifest` u. a.) sowie unter `/_app/immutable/`, `/assets/` und `/static/` laufen nicht mehr ins Limit der Route. Bisher bekam eine Web-App hinter Edge beim ersten Aufruf Hunderte 429-Antworten und blieb leer, etwa die Oberfläche einer Fernsupport-Sitzung über das Relay. Seiten, API-Aufrufe und alle anderen Methoden zählen weiter; Handbuch und Fernsupport-Anleitung erklären die Regel und empfehlen für die Relay-Routen kein eigenes Limit.
- **Fernsupport und „Ansicht übernehmen“:** Der farbige Rahmen mit der Leiste oben passt jetzt genau ins Fenster; Seitenleiste und Inhalt scrollen darin, statt die Seite höher als den Bildschirm zu machen.
- **Komplettsicherung:** Die Statusabfrage eines laufenden Imports las den Fortschritt gleichzeitig mit dem Einspielen; sie liest ihn jetzt nur noch geschützt oder aus der Datenbank. Alte Import-Sitzungen werden nicht mehr aufgeräumt, solange sie einspielen.

## [0.7.0] – 2026-12-19

### Hinzugefügt

- **App-Katalog mit 40 Apps:** neu u. a. Matrix Synapse (mit Element), Mattermost, Rocket.Chat, Forgejo, Woodpecker CI, Grafana, Prometheus, Loki, Pi-hole, AdGuard Home, WireGuard (wg-easy), authentik, Zigbee2MQTT, Node-RED, Ghost, FreshRSS und Stirling-PDF. Logos (wo die Lizenz es erlaubt, geprüft gegen eine Allowlist), neue Kategorie Kommunikation, Stichwortsuche und Hinweise für Apps mit besonderen Anforderungen (UDP, Port 53, USB-Geräte, Host-Netz, Docker-Socket) mit Links ins neue Handbuchkapitel „Apps mit besonderen Anforderungen“.
- **Portprüfung beim Installieren und Deployen:** Die Installationsseite einer App prüft jeden Host-Port je Protokoll (TCP, UDP, TCP+UDP) live neben dem Feld und beim Installieren noch einmal auf dem Server; „Prüfen & deployen“ im Stack zeigt dasselbe für alle `ports:` (auch `/udp`, Bereiche und feste Adressen). Belegt durch einen anderen Container (mit Link, wenn du ihn sehen darfst), durch CON10ER selbst (Oberfläche, Edge, DNS-Server, TCP-Routen) oder durch ein Programm außerhalb von Docker – das findet ein kurzer Prüf-Container über die Docker-API, auf diesem Server wie auf Agent- und TCP-Hosts (`CON10ER_PORT_PROBE=off` schaltet ihn ab, solche Ports gelten dann als „unbekannt“). Nur sicher belegte Ports sperren die Installation; „Nächsten freien Port vorschlagen“ hilft. Hinweise zu Port 53, Ports unter 1024, UDP und Firewall verlinken das Handbuch. Neuer Endpunkt `POST /environments/{envId}/ports/check` und Assistenten-Werkzeug `host_ports_check`.
- **Komplettsicherung:** Ein ganzer Mandant in einer verschlüsselten Datei (`.c10backup`) – Stacks, Domains und Routen, Tresor, Benutzer, Rollen und Gruppen (mit 2FA), Benachrichtigungen, Zeitpläne, Backup-Richtlinien und -Ziele, Apps und Wartungsfenster; Volume-Daten wahlweise als Verweis auf die Snapshots im Ziel oder in der Datei. Neuer Reiter unter Backups mit Dateiliste, Verlauf und „Jetzt sichern“.
- **Sicherungsschlüssel:** Passphrase und einmaliger Wiederherstellungscode öffnen einen Schlüssel, mit dessen öffentlichem Teil der Server nachts ohne Passphrase sichert. Lesbarer Kopf ohne Namen, jeder Teil einzeln verschlüsselt (AES-256-GCM) und die Datei signiert; für einzelne Dateien geht auch eine eigene Passphrase.
- **Import mit Vorschau:** Datei hochladen (bis 5 GB) oder aus einem Ziel öffnen, entsperren und vor dem Einspielen sehen, was neu, ersetzt, unverändert oder ein Konflikt ist. Modi „Nur fehlende“, „Ersetzen“ und „Als Kopie“, Zuordnung von Hosts und Zielen, Konflikte müssen entschieden sein. Vorher legt CON10ER einen Sicherungspunkt an; „Rückgängig machen“ geht 7 Tage lang. Fortschritt, Protokoll und Bericht (auch als PDF) mit DNS-Prüfung und Liste, wer Bescheid bekommt.
- **Teilsicherung:** einzelne Stacks samt allem, was sie brauchen (Tresor-Einträge, Domains, Zeitpläne, Richtlinien, Alarme).
- **Zeitplan:** tägliche oder wöchentliche Komplettsicherung mit Aufbewahrung, Rücksicht auf Wartungsfenster, wöchentlicher Prüfung der Datei im Ziel ohne Schlüssel und Probe-Wiederherstellung mit Passphrase. Fehler melden sich im Eingang und über die Benachrichtigungen.
- **Server-Sicherung und Umzug:** Unter Einstellungen › Server sichert der Betreiber alle Mandanten und die Server-Einstellungen (ohne Lizenz und Zertifikate). Ein frisch installierter Server bietet bei der Ersteinrichtung „Aus Sicherung wiederherstellen“; der Bericht listet die DNS-Einträge, die Lizenz und fertige Befehle für die Agenten.
- Neue Rechte `backup:full-export` und `backup:full-import`, Audit-Einträge für Sichern, Herunterladen, Prüfen, Importieren und Rückgängig, Werkzeuge für den KI-Assistenten und das Handbuch-Kapitel „Komplettsicherung & Umzug“.

## [0.6.1] – 2026-12-18

### Behoben

- Fernsupport: Der erste Seitenaufruf über support.con10er.com scheiterte mit „500 – Internal Error“, weil das Relay die vielen gleichzeitig geladenen Programmdateien der Oberfläche als zu viele Anfragen abwies (429). Statische Dateien sind jetzt vom Limit ausgenommen, das Limit für übrige Anfragen ist höher, und Ablehnungen sowie Verbindungsfehler stehen im Relay-Log.
- Das Web-App-Manifest wird mit Anmeldedaten geladen (kein 401 mehr in der Konsole bei Fernsupport-Sitzungen).
- Profilbild: Bilder bis 20 MB werden im Browser quadratisch zugeschnitten und verkleinert, statt mit „bis 256 KB“ abgelehnt zu werden.
- Einstellungen: mehr Platz für den Inhalt (schmalere Ebenen-Navigation, Hinweise unter dem Eintrag statt daneben, breitere Seite auf großen Bildschirmen); die Audit-Log-Tabelle passt ohne Abschneiden.
- Anmeldung mit zweitem Faktor: Die Auswahl „Sicherheitsschlüssel / Authenticator-App / Wiederherstellungscode“ läuft nicht mehr aus der Karte, die Verfahren stehen untereinander.

## [0.6.0] – 2026-12-18

### Hinzugefügt

- **Neue Seitenleiste:** 15 statt 22 Einträge, nur noch die tägliche Arbeit. Jobs ist ein Reiter von „Zeitpläne & Jobs“; Einstellungen und Hilfe & Support stehen unten. „Eingang“ oben rechts ersetzt die Glocke: Freigaben, die auf dich warten, und Hinweise wie ablaufende Tresor-Einträge, Alarme, kritische Lücken oder ein Update.
- **Einstellungen nach Ebenen und Farben:** Persönlich (grün), Mandant (blau-violett), Provider (lila), Server (orange, nur Betreiber). Getrennte Audit-Logs für Mandant und Server; Mandanten sehen ihre eigenen IPs (nur lesen). Alte Links leiten weiter.
- **Hilfe & Support:** Handbuch, Status & Diagnose, Kontakt, Über CON10ER; Support-Paket für Betreiber (ZIP mit Protokollen, Status und Einstellungen ohne Geheimnisse, auch ohne Tresor-Werte).
- **Ansicht übernehmen:** Betreiber sehen CON10ER für begrenzte Zeit als Mandanten-Admin, als bestimmte Person oder als Provider – mit Grund, Dauer und Modus („Nur ansehen“ oder „Ändern erlauben“ mit erneuter Bestätigung). Farbiger Rahmen und Leiste, eigene Werkzeuge ausgeblendet, „Warum sieht sie das?“. Jede Aktion steht im Server- und im Mandanten-Audit-Log; Betroffene bekommen einen Hinweis. Support-Zugänge mit Regeln.
- **Provider und Unter-Mandanten (Provider-Edition):** Provider verwalten eigene Kunden als Unter-Mandanten mit Kontingenten; Betreiber sehen den Mandanten-Baum.
- **KI-Assistent pro Mandant:** Freigabestufen, Werkzeuge, Not-Aus, Rechte und Wartungsfenster gelten je Mandant; die KI-Anbindung bleibt beim Betreiber.
- **Fernsupport:** Betreiber (und auf Wunsch Mandanten-Admins) geben dem CON10ER-Support unter Hilfe & Support › Fernsupport für 1 Std., 24 Std. oder 7 Tage einen Zugang frei – nur ansehen oder mit Änderungen, nur für gewählte Mandanten. Der Server baut selbst eine Verbindung zu support.con10er.com auf (kein offener Port), zeigt einen einmaligen Code, prüft jede Anmeldung des Supports selbst, zeigt live, was der Support tut, und trennt mit „Sofort trennen“ sofort. Neues Programm und Image `con10er-relay`.
- **Support-Anfragen:** Unter Hilfe & Support › Anfragen stellt jede Person eine Anfrage; sie wandert Ebene für Ebene nach oben (Mandanten-Admin, Provider, Betreiber). Support-Eingang mit internen Notizen, Weitergabe und „Ansicht übernehmen“. Betreiber mit bezahlter Lizenz geben Anfragen an den Hersteller weiter (mit Support-Paket, Namen ersetzbar); Antworten kommen zurück, „Fernsupport anfragen“ öffnet die Freigabe vorausgefüllt.
- **Token erstellen** mit Vorlagen wie „Server-Automatik (Deploy + Domains)“, durchsuchbarer eigener Auswahl und Zusammenfassung; neue Handbuch-Anleitung „API-Token für Automatisierung anlegen und sicher auf dem Server ablegen“.

### Geändert

- Dialoge passen immer ins Browserfenster; Kopf und Schaltflächen bleiben sichtbar.
- Alle Rechte haben verständliche Bezeichnungen auf Deutsch und Englisch.
- Domains-Übersicht und „Domain bearbeiten“ zeigen „gültig bis …“ mit Hinweis auf eine pausierte Erneuerung; Zusatznamen als eigene Zeilen; Host-Spalte zeigt, wie CON10ER Edge den Host erreicht.

### Behoben

- CON10ER Edge verwendet gespeicherte Zertifikate nach Neustarts, Updates und Routen-Änderungen zuverlässig weiter; vorher konnte beim Start eine unnötige Neubestellung entstehen (bis zum Let's-Encrypt-Limit). Bei einem Ratenlimit wartet Edge bis zum genannten Zeitpunkt (auch über Neustarts) und behält das gültige Zertifikat.
- Zusatznamen an Stack-Routen bleiben bei „Domain zuweisen“ erhalten.
- Terminals und Log-Streams einer übernommenen Ansicht enden mit der Ansicht.
- Handbuch: nummerierte Schritte zählen nach einem Codeblock richtig weiter.

## [0.5.0] – 2026-12-18

### Hinzugefügt

- **Tresor** – alle Zugangsdaten eines Mandanten an einem Ort (Token, Benutzer + Passwort, SSH-Schlüssel, Registry- und Git-Zugänge, sonstige Secrets). Werte sind nur schreibbar und werden nie wieder angezeigt, auch nicht Administratoren.
- Stack-Secrets können auf einen Tresor-Eintrag verweisen (auch Benutzername oder Passwort einzeln); der Wert wird erst beim Deploy auf dem Server eingesetzt.
- „Wert erneuern“ zeigt die betroffenen Stacks und startet sie auf Wunsch gleich neu; der Secrets-Tab meldet neue Werte mit „Jetzt neu starten“. Gleiche Werte in mehreren Stacks lassen sich „In Tresor verschieben“.
- Erlaubte Ziele, KI-Nutzung (Aus / Nur lesen / Lesen und schreiben, Freigabe für Schreibaktionen, eingebauter Assistent / MCP) und Ablaufdatum mit Erinnerung (Ereignis `vault.expiring`) pro Eintrag; Nutzungsprotokoll je Eintrag.
- **Tresor für KI:** Der Assistent und MCP-Clients (z. B. Claude Code) nutzen GitHub-Tokens aus dem Tresor, ohne den Wert je zu sehen – `github.repo.read`, `github.file.read` und `github.pull_request.status` lesen ohne Rückfrage, `github.pull_request.create` legt nach Freigabe einen eigenen Branch `c10/…` an, committet dort und öffnet einen Pull Request. Direkt auf `main` schreibt CON10ER nie; Versuche stehen als „blockiert“ im Nutzungsprotokoll.
- Chat-Karten zeigen Repository, Branch, die geänderten Zeilen und den genutzten Tresor-Eintrag, Freigeben/Ablehnen direkt im Chat und danach den Link zum Pull Request.
- Freigaben: eigene Ansicht für KI- und MCP-Schreibaktionen mit Tresor-Zugang; neue Vier-Augen-Regel „KI-Schreibaktionen mit Tresor-Zugang“.
- Neu: `CON10ER_GITHUB_API_URL` für GitHub Enterprise. Handbuch-Artikel „Tresor“ und „GitHub-Token für den Assistenten“.

### Geändert

- Git- und Registry-Zugangsdaten wurden beim Update in den Tresor übernommen (gleiche ID, gleicher Wert); Stacks, App-Kataloge und Image-Pulls arbeiten unverändert weiter. Registry-Zugangsdaten gehören jetzt zum Mandanten. „Git-Zugangsdaten“ in der Seitenleiste heißt jetzt „Tresor“; Einstellungen › Registries verweist dorthin.
- Neue Rechte `vault:read` und `vault:manage`; wer Git-Zugangsdaten sehen oder verwalten durfte, behält den Zugriff.

### Behoben

- Domain-Assistent und Dialoge: Eingaben bleiben erhalten, während die Seite im Hintergrund neu lädt (eingetippte Domain wurde nach wenigen Sekunden geleert; ebenso Image-Feld der grafischen Ansicht, Begründung im Deploy-Dialog und Alarmregel-Editor).
- Texte: korrekte Einzahl/Mehrzahl, z. B. „Schritt 1 wird sofort ausgeführt.“ bzw. „Schritte 1–3 werden …“, sowie bei weiteren Zählern.

## [0.4.3] – 2026-12-18

### Hinzugefügt

- **E-Mail-Versand als Server-Einstellung:** Der SMTP-Zugang für System-Mails (Bestätigungslinks, „Passwort vergessen“, Sicherheitshinweise, persönliche Benachrichtigungen) wird jetzt direkt unter **Einstellungen › E-Mail-Versand** eingerichtet – mit Status, Validierung, verschlüsselt gespeichertem Passwort, optionalem „Antwort an“, **Test an mich** (auch an eine noch unbestätigte Adresse, mit lesbarer SMTP-Fehlermeldung) und **Versand ausschalten**. Die Karte „System-E-Mail“ unter Benachrichtigungen entfällt; ein in 0.4.2 gewählter E-Mail-Kanal wird beim Update samt Passwort automatisch übernommen.
- **E-Mail-Kanäle mit Server-Versand:** Kanäle vom Typ E-Mail können „Server-E-Mail-Versand verwenden“ und brauchen dann nur noch Empfänger; bestehende Kanäle behalten ihren eigenen SMTP-Server. Freigeben dürfen das nur Server-Administratoren; Admins eines Mandanten tragen einen eigenen SMTP-Server ein.
- **Mein Konto** hat eine eigene Seite (`/account`) mit Profil, E-Mail-Adresse, persönlichen Benachrichtigungen, Passwort, Sicherheit und Sitzungen.

### Geändert

- **Navigation neu geordnet:** Das Benutzermenü enthält nur noch Persönliches (Mein Konto, Kontosicherheit, Passwort ändern, Sitzungen, Sprache, Abmelden). Jobs, Freigaben, Benachrichtigungen und Git-Zugangsdaten stehen jetzt in der Seitenleiste; Zugriff, Audit-Log, Mandanten und Einstellungen unter „Verwaltung“.
- **Einstellungen** enthält nur noch Server-Einstellungen (Anmeldung, E-Mail-Versand, Server & TLS, Registries, KI-Assistent, Updates, Lizenz, Netzwerk) und erscheint nur für Konten mit passendem Recht. Benutzer samt Profil verwaltest du unter **Zugriff › Benutzer**, die Vier-Augen-Regeln unter **Freigaben › Vier-Augen-Regeln**. Alte Links (`/settings?tab=account`, `tab=users`, `tab=approvals`) leiten automatisch weiter.
- **API:** `GET/PUT /settings/system-email` liefern bzw. nehmen jetzt die SMTP-Felder (`host`, `port`, `tls`, `username`, `password`/`clearPassword`, `from`, `replyTo`, `passwordSet`) statt `channelId`/`channels`; neu ist `DELETE /settings/system-email`.

## [0.4.2] – 2026-12-17

### Hinzugefügt

- **KI-Assistent ohne Dienstkonto-Verwaltung: Zugänge entstehen automatisch.** Einstellungen › KI-Assistent ist neu
  gegliedert: „Chat in CON10ER“ (Anbieter, Schlüssel, Modell), „Was darf der Assistent?“ und „Mit Claude, Codex & Co.
  verbinden“; Dienstkonten und Tokens von Hand stehen nur noch unter „Erweitert“. Claude per OAuth bekommt beim
  Zustimmen automatisch einen eigenen Zugang (wird beim erneuten Verbinden wiederverwendet; anderes Konto nur unter
  „Erweitert“). „Zugang für ein Programm erstellen“ (Claude Code, Codex, Cursor, Anderes) legt Konto und Token (90 Tage)
  an und zeigt den fertigen Befehl bzw. die Konfiguration einmalig an; 7 Tage vor Ablauf erinnert die Benachrichtigung
  `assistant.access.expiring`. Automatisch angelegte Konten ohne gültigen Zugang werden nach 30 Tagen still entfernt
  (Audit `assistant.access.cleanup`). „Was darf der Assistent?“ wählt „Nur lesen“ oder „Lesen und Änderungen
  vorschlagen“ (Standard) und optional bestimmte Hosts; das gilt für Chat, MCP, Tokens von Assistent-Konten und die
  Ausführung ihrer Pläne. Der Chat braucht weiterhin kein Dienstkonto (er handelt mit den Rechten der Person, begrenzt
  durch diese Einstellung). Bestehende Dienstkonten und Tokens funktionieren unverändert. Neue Endpunkte
  `GET`/`POST /assistant/access`, neue Felder `access` und `environmentIds` in den Assistent-Einstellungen.
- **KI-Assistent: Modell aus einer Liste wählen.** Unter Einstellungen › KI-Assistent fragt CON10ER nach Basis-URL
  und API-Schlüssel beim Anbieter `GET /v1/models` ab (Anthropic Models API mit Paginierung oder OpenAI-kompatible
  Liste; Knopf „Modelle laden“, neueste zuerst, Anzeige mit Name und ID, Cache 1 Stunde). Ohne neuen Schlüssel nutzt
  der Abruf den gespeicherten; der Schlüssel geht nie an den Browser. Eigene Endpunkte unterliegen denselben Regeln
  wie der Chat (intern nur mit `CON10ER_ASSISTANT_ALLOW_PRIVATE`/`_ALLOW_HOSTS`). Ist die Liste nicht abrufbar,
  bleibt das Freitextfeld mit klarer Meldung („anderes Modell eintragen“). Neuer Endpunkt `POST /assistant/models`.
- **OAuth-Anmeldung für den MCP-Server – Claude (claude.ai) ohne Token verbinden.** `/mcp` ist jetzt auch ein
  OAuth-2.1-Autorisierungsserver nach der MCP-Spezifikation (Revision 2026-07-28): Protected Resource Metadata
  (RFC 9728, `/.well-known/oauth-protected-resource/mcp`), Server-Metadaten (RFC 8414,
  `/.well-known/oauth-authorization-server`), `401` mit `WWW-Authenticate: Bearer resource_metadata="…"`, Clients mit
  Client ID Metadata Document (`client_id_metadata_document_supported`), PKCE nur mit S256, Ressourcenbindung an
  `<CON10ER_PUBLIC_URL>/mcp` (RFC 8707), `iss` in der Antwort (RFC 9207), Widerruf (RFC 7009). In Claude genügt ein
  benutzerdefinierter Konnektor mit der Adresse, Anmeldemethode OAuth und „OAuth-Client von Claude (CIMD)“; danach
  meldest du dich wie gewohnt bei CON10ER an (Passwort, zweiter Faktor, OIDC) und stimmst auf einer neuen
  Zustimmungsseite zu: Client mit Adresse und Logo, Rücksprung-Host (Warnung bei localhost), Dienstkonto mit der Rolle
  Assistent (vorhandenes oder neues). Zustimmen darf nur, wer `token:manage` hat. Der Client arbeitet genau wie ein
  API-Token dieses Dienstkontos (gleiche Rechte, Mandant, Freigabepflicht; Audit mit dem OAuth-Client).
  Zugriffstokens gelten 1 Stunde, Refresh-Tokens rotieren und gelten 30 Tage gleitend; ein wiederverwendetes
  Refresh-Token oder ein zweimal eingelöster Code widerruft den ganzen Zugriff. Neu unter Einstellungen › KI-Assistent:
  **Verbundene Clients** (Client, Dienstkonto, Zustimmung, zuletzt benutzt, Widerrufen). Der Not-Aus sperrt auch
  OAuth-Clients. Der Abruf der Client-Dokumente ist gegen SSRF geschützt (keine internen Adressen, keine
  Weiterleitungen, höchstens 16 KiB, Cache); neue Variable `CON10ER_OAUTH_ALLOW_HOSTS` für Ausnahmen. Der bisherige Weg
  mit `Authorization: Bearer c10t_…` bleibt unverändert. Neue Migration 00052.
- **Vollständiges Benutzerprofil unter Einstellungen › Mein Konto.** Anzeigename, Sprache (gilt ab der Anmeldung auf
  jedem Gerät), Zeitzone (für Zeitangaben in Oberfläche und E-Mails) und Profilbild (PNG/JPEG/WebP bis 256 KB, vom
  Server quadratisch auf 256 px neu kodiert, ohne Metadaten; sonst Initialen auf fester Farbe), dazu Passwort, zweiter
  Faktor, eigene API-Tokens und aktive Sitzungen an einem Ort. Migration `00054_user_profile` (SQLite und PostgreSQL).
- **E-Mail-Adresse je Benutzer** (eindeutig pro Installation, ohne Beachtung der Groß-/Kleinschreibung, optional). Eine
  neue Adresse gilt erst nach dem Bestätigungslink (24 Stunden, einmalig, nur als Hash gespeichert); bis dahin bleibt
  die alte gültig und bekommt einen Hinweis. Admins sehen und setzen Adressen in der Benutzerverwaltung (neue Spalte
  E-Mail-Adresse); als bestätigt gilt eine Adresse nur, wenn der Admin das ausdrücklich ankreuzt. Die Ersteinrichtung
  fragt die Adresse optional ab, Administratoren ohne Adresse sehen einen wegklickbaren Hinweis. Konten aus OIDC und
  LDAP übernehmen die Adresse vom Anbieter (bestätigt bei `email_verified` bzw. aus dem Verzeichnis) und ändern sie dort.
- **Passwort vergessen** auf der Anmeldeseite für lokale Konten mit bestätigter Adresse: Link für eine Stunde und
  einmalig, gleiche Antwort für jede Eingabe (keine Konto-Erkennung), begrenzt je Adresse und je Konto; danach sind
  alle Sitzungen beendet, ein zweiter Faktor bleibt Pflicht. Alles steht im Audit-Log.
- **Benachrichtigungen per E-Mail je Benutzer** (nur an bestätigte Adressen): Vier-Augen-Anträge, die man freigeben
  darf, Ergebnis eigener Anträge, Monitoring-Alarme über den neuen Kanaltyp „E-Mail an Benutzer“ (auch in Alarmregeln
  nutzbar) und ablaufende Zertifikate. Sicherheitshinweise (unbekanntes Gerät, zweiter Faktor geändert, API-Token
  angelegt, Passwort oder Adresse geändert) gehen immer raus.
- **System-E-Mail** unter Benachrichtigungen: ein vorhandener E-Mail-Kanal (SMTP) wird Absender für Bestätigungslinks,
  „Passwort vergessen“, Sicherheitshinweise und persönliche Mails, mit Testversand an die eigene Adresse. Ohne
  System-E-Mail sind diese Funktionen aus und die Oberfläche sagt es.
- API: `/auth/me/profile`, `/auth/me/email`, `/auth/me/avatar`, `/auth/email/confirm`, `/auth/password/forgot`,
  `/auth/password/reset`, `/users/{userId}/avatar`, `/settings/system-email`; `User` hat `email`, `emailVerified`,
  `pendingEmail`, `locale`, `timezone`, `avatarAt`. Der KI-Assistent liest nur das eigene Profil (`get_my_account`)
  und sieht keine Adressen anderer Benutzer.

## [0.4.1] – 2026-12-17

### Hinzugefügt

- **Stack-Editor: fehlende Variablen direkt eintragen.** CON10ER analysiert die Interpolation der `compose.yaml`
  (`${VAR}`, `$VAR`, `${VAR:-…}`, `${VAR-…}`, `${VAR:?}`, `${VAR?}`, `${VAR:+…}`, verschachtelt, `$$`) und zeigt pro
  Variable den Stand (in `.env`, als Secret, Standardwert, fehlt; Pflicht bei `:?`/`?`). Fehlende Variablen stehen
  in den Tabs **Secrets** bzw. **.env** im Kasten „Von der Compose-Datei erwartet“ mit vorbelegtem Namen – nur
  noch den Wert eintragen (Secrets maskiert mit Anzeigen-Knopf) und „Alle speichern“; `.env`-Werte kommen ans Ende
  der `.env` (leere `NAME=`-Zeilen werden ersetzt). Vorschlag Secret oder `.env` nach dokumentierter
  Namensheuristik (`SECRET`, `PASSWORD`, `TOKEN`, `KEY` …; `…_FILE`/`…_PATH`/`PUBLIC` nicht; `CLIENT_ID` nur mit
  passendem `…_SECRET`), pro Zeile umstellbar. Tab-Zähler „Secrets 0 · 5 fehlen“, das Prüfungs-Panel verlinkt
  jede fehlende Variable auf ihr Feld. Neuer Endpunkt `GET /api/v1/stacks/{id}/variables`, `variables` im
  Ergebnis von `validate` und Assistent-/MCP-Werkzeug `stack_variables` (nur Namen und Stand, nie Werte).
- **Domains: Zusatznamen mit Weiterleitung.** Eine Route ohne Pfad (und im Assistenten „Domain zuweisen“ jeder
  Dienst mit Haupt- oder Subdomain) bekommt weitere Hostnamen, z. B. `www.con10er.com` und `con10er.de`; wahlweise
  mit dauerhafter Weiterleitung (301, Pfad bleibt) auf den Hauptnamen oder mit demselben Ziel (Pfad-Routen
  eingeschlossen). CON10ER Edge holt für jeden Zusatznamen ein Zertifikat (HTTP-01), der Assistent nennt die
  nötigen DNS-Einträge (auch außerhalb der Domain). API: `aliases`/`redirectAliases` an Routen und
  Domain-Entscheidungen; Zusatznamen dürfen nicht Hostname einer anderen Route sein. Mit GateControl antwortet nur
  der Hauptname (Hinweis an der Route).
- **Nach dem ersten Deploy** eines Stacks ohne Domain bietet der Stack direkt „Domains einrichten“ an (öffnet den
  Domain-Assistenten).
- **Stackliste: CON10ER selbst** (das per `install.sh` gestartete Compose-Projekt, erkannt am Label
  `io.con10er.role` bzw. am eigenen Container) ist als „CON10ER selbst“ gekennzeichnet, ohne „Übernehmen“, mit
  Verweis auf Einstellungen › Updates; das Übernehmen lehnt auch die API ab.

### Behoben

- **Stack-Prüfung meldete „Alle Variablen gesetzt“, obwohl Pflichtvariablen fehlten** (`${VAR:?}` ohne Wert, z. B.
  fünf fehlende Stripe-Secrets): Compose bricht bei der ersten fehlenden Pflichtvariable ab und meldet nicht
  gesetzte Variablen nur als Warnung. Grün erscheint jetzt nur, wenn wirklich keine Variable fehlt; sonst listet
  die Prüfung alle fehlenden (Pflicht rot) mit Link zum Eingabefeld.
- **Dashboard „Letzte Aktivität“** zeigte Aktionen wie `tls.update · tls` als Rohcode. Alle Audit-Aktionen des
  Servers haben jetzt eine Phrase (DE/EN, z. B. „hat die HTTPS-Einstellungen geändert“, Versuche „wollte …“); die
  Liste der Aktionscodes ermittelt ein Go-Test aus dem Quelltext, `npm test` prüft die Phrasen.
- **Stack-Zählung uneinheitlich:** Seitenleiste „Stacks 1“, Dashboard „0 Stacks“. Beide zählen jetzt verwaltete
  Stacks; nicht verwaltete Compose-Projekte stehen separat („+1 nicht verwaltet“, Tooltip in der Seitenleiste).
- **Domains mit CON10ER Edge zeigten GateControl-Texte:** Domain-Assistent („Wir prüfen zuerst, ob die Domain auf
  GateControl zeigt“, Hinweis „nicht mit GateControl verbunden“, „Zertifikate: durch GateControl“, Feld
  „Gateway“), Routen-Dialog („HTTPS mit Zertifikat von GateControl“, „Host (Gateway)“), Stack-Tab Domains („So
  fließt der Verkehr“, „gültig · GateControl“, „kein Gateway“), Domain-Übersicht und DNS-Karten. Alle Texte
  richten sich nach dem Eingang: mit Edge Ziel-IP des Servers bzw. Mandanten, „Zertifikate: CON10ER Edge (HTTP-01
  pro Hostname, Wildcard per DNS-01 mit Pro)“, „HTTPS mit Let’s-Encrypt-Zertifikat (CON10ER Edge)“ bzw.
  „Wildcard-Zertifikat *.domain“, Feld „Host“; ohne Eingang ein Hinweis, dass Routen nur gespeichert werden.
  `npm test` prüft, dass diese Ansichten bei Edge keine GateControl-Texte liefern; ein Server-Test prüft, dass
  „Domain zuweisen“ bei Edge aktive Edge-Routen erzeugt.

- **Installationsskript: Weboberfläche nicht mehr ungewollt öffentlich (unverschlüsselt) erreichbar.** Docker
  veröffentlicht Ports an der Firewall des Hosts vorbei; mit `--edge` und Domain lag Port 8080 bisher bis zum
  Einschalten von HTTPS unverschlüsselt im Internet. Neue Variable `CON10ER_BIND` (Host-Adresse der Weboberfläche,
  `compose.yaml`: `${CON10ER_BIND:+${CON10ER_BIND}:}${CON10ER_PORT:-8080}:8080`): ohne `--domain`/`--edge` leer wie
  bisher (alle Adressen, IPv4 und IPv6), mit `--domain` oder `--edge` `127.0.0.1`. Neue Optionen `--bind ADRESSE`
  (`all` = alle Adressen) und `--local`, auch für bestehende Installationen. Die Ausgabe nennt bei lokaler Bindung den
  SSH-Tunnel (`ssh -L 8080:127.0.0.1:8080 <benutzer>@<server>`, dann `http://localhost:8080`) und mit `--edge` die
  Schritte in der Oberfläche (HTTPS unter Einstellungen › Server & TLS, Domains › Eingang auf CON10ER Edge); 80/443
  antworten erst danach. Bestehende Edge-Installationen mit öffentlichem Port 8080 behalten ihre Bindung, das Skript
  warnt aber bei jedem Aufruf und nennt den Befehl zum Umstellen (`--update --local`).
- **Installationsskript: `CON10ER_PORT=127.0.0.1:8080` in der `.env`** (Workaround für die Bindung) ergab beim Update
  kaputte Adressen (`http://127.0.0.1:127.0.0.1:8080/…`) und eine fehlschlagende Prüfung der Ersteinrichtung. Das
  Skript liest Adresse und Port jetzt getrennt und teilt die Zeile in `CON10ER_BIND` und `CON10ER_PORT` auf, sobald die
  `compose.yaml` `CON10ER_BIND` kennt (nur diese Zeilen, Rest der `.env` und Rechte 600 bleiben; die Adresse bleibt
  gleich). Leitet Port 8080 nach dem Einschalten von HTTPS weiter, zeigt es nicht mehr fälschlich den
  Setup-Token-Hinweis.
- **Probelauf (Prüfen) eines Stacks nutzt die hinterlegten Registry-Zugangsdaten; private Images schlugen mit
  unauthorized fehl.** `docker compose up --dry-run` lädt fehlende Images wie der Deploy, bekam die Anmeldungen aber
  nicht; der eigentliche Deploy hätte funktioniert. Die übrigen Compose- und Swarm-Aufrufe, die Images laden (Deploy,
  Git- und Auto-Deploy, Domain-Übernahme, App-Installation und -Update, Stack-Aktionen Pull und Neu erstellen,
  Swarm-Stacks), nutzten die Zugänge bereits.
- **Routen-Dialog (Domains): Eingaben bleiben beim Aktualisieren erhalten.** Die Domains-Seite lädt Hosts und Routen
  alle paar Sekunden neu; dabei setzte der Dialog Projekt, Dienst und Port im Container zurück, sobald man in ein
  anderes Feld wechselte. Das Formular wird jetzt nur noch beim Öffnen gefüllt.

## [0.4.0] – 2026-12-17

Vierte Vorabversion: eigener Eingang, alle Plattformen, Betrieb und Editionen (M30 bis M36, siehe `docs/konzept.md`,
Abschnitt 12.3). Neue Migrationen 00035 bis 00046 und 00050 laufen beim Start automatisch (00047 bis 00049 sind nicht
vergeben); vorher ein Backup anlegen. Hinweise zum Update stehen unten unter „Upgrade-Hinweise“.

### Hinzugefügt

- **Mandanten (M35):** Organisationen auf einer Instanz mit eigenen Hosts, Stacks, Benutzern, Gruppen, Rollen,
  Git-Quellen, Backups, Benachrichtigungen, Domains und Audit-Log; `tenant_id` in allen Kerntabellen, bestehende
  Daten liegen im Mandanten „Standard“. Plattform-Administratoren sehen alle Mandanten („Alle Mandanten“ im
  Umschalter der Seitenleiste), verwalten die Hosts und weisen sie zu – ein Host gehört genau einem Mandanten.
  Bindungen mit Geltungsbereich global, Mandant oder Umgebung; Kontingente für Hosts, Stacks und Speicher; Seiten
  „Mandanten“ und „Mandant“ (Hosts zuweisen, Benutzer einladen und entfernen, Sperren, „Als Mandant ansehen“);
  Plattform-Administratoren bearbeiten, sperren und löschen Benutzer jedes Mandanten auch aus „Alle Mandanten“
  über `/users/{id}` (Audit im Mandanten), Mandanten-Admins sehen weiterhin nur ihren Mandanten.
  Abgelehnte oder fehlgeschlagene Versuche heißen im Audit-Kasten des Mandanten und in „Letzte Aktivität“ auf dem
  Dashboard „wollte … anlegen“ mit Kennzeichen „abgelehnt (Lizenzgrenze)“ bzw. „fehlgeschlagen“, nicht mehr wie
  erledigte Arbeit. **Eigene
  öffentliche IP pro Mandant** (IPv4 und/oder IPv6): CON10ER erkennt die Adressen des Servers, prüft sie am Interface
  und auf 80/443 und zeigt die Einrichtung für netplan, ifupdown und die Anbieter-Konsole (Einstellungen › Netzwerk);
  CON10ER ändert das Betriebssystem nicht. Neue Rechte `tenant:manage` und `approval:manage`.
- **Vier-Augen-Freigaben (M35):** standardmäßig überall aus; Regeln pro Mandant für Host-Terminal, Deploy auf
  bestimmten Hosts oder Tags (auch Deploys nach Domain-Änderungen und App-Installationen), kritische Pläne des
  Assistenten und Backup-Wiederherstellung (Einstellungen › Freigaben). Wer freigeben darf, steht im Benutzerprofil
  („Darf Vier-Augen-Freigaben erteilen“); niemand gibt den eigenen Antrag frei. Gilt für Oberfläche, REST, Chat und MCP.
- **Editionen und Lizenz über ACTIV.8 (M34):** Community (kostenlos, 3 Hosts), Pro (20 Hosts, OIDC/LDAP,
  Vier-Augen, Alarm-Eskalation, App-Kataloge aus Git, Wildcard-Zertifikate), Provider (Mandanten, eigene IP pro
  Mandant, eigenes Branding, bevorzugter Support) und Betreiber (intern). Der Schlüssel (`CNTR-…`) wird an die
  Installations-ID gebunden, das signierte Token (EdDSA) offline geprüft, online alle 24 h; 14 Tage Kulanz bei
  Ablauf oder Verbindungsproblemen, danach nur Pro-Funktionen gesperrt – Container laufen weiter, nichts wird
  gelöscht. Seite Einstellungen › Lizenz mit Plänen und Preisen, „Upgrade“ und „Abo verwalten“ im Shop
  (con10er.com) und sofortiger Neuprüfung nach der Rückkehr; **Server ohne Internet:** signierte Lizenzdatei,
  öffentliche ACTIV.8-Schlüssel und EOL-Datei hochladen. **EOL:** täglicher Abruf der Ankündigung zum Ende der
  Unterstützung, Banner für Administratoren; Lifetime-Lizenzen laufen danach ohne ACTIV.8 weiter. Benachrichtigungen
  `license.expiring`, `license.grace`, `license.expired`, `license.invalid`.
- **CON10ER Edge (M30):** eingebauter Eingang im Server-Prozess, kein zusätzlicher Container; wählbar unter
  Domains › Eingang: GateControl, CON10ER Edge oder keiner. HTTP, HTTPS und TCP (mit und ohne TLS-Terminierung) auf
  80/443 und den Ports der Routen, Pfade mit Präfix-Entfernung, HTTP→HTTPS, HSTS, IP-Freigaben, Rate-Limit,
  Body-Limit und Zugriffslog. Entfernte Hosts erreicht Edge über die bestehende Agent-Verbindung (Hosts nur per
  Docker-TCP brauchen für Domains den Agenten). Let’s-Encrypt-Zertifikate per HTTP-01, Erneuerung 30 Tage vor
  Ablauf. **Routen-Login:** eigene Routen-Benutzer (Argon2id, mit Ablaufdatum) oder Anmeldung über CON10ER mit 2FA,
  OIDC und Gruppen; Pfad-Routen ohne eigenen Login erben Login und Routen-Benutzer der Route ohne Pfad, bis ihnen
  eigene Routen-Benutzer zugewiesen sind. Mit Mandanten-IPs antworten die Routen eines Mandanten nur auf dessen IP.
- **Alle Plattformen (M31):** Domains über CON10ER Edge auch für Swarm (Agent auf dem Manager, `attachable`
  Overlay-Netze mit Hinweis, wenn ein Netz es nicht ist) und Kubernetes (Edge-Agent als Deployment in
  `con10er-system` mit NetworkPolicy, Ziele `<dienst>.<namespace>.svc`, „Domain zuweisen“ bei Services);
  GateControl-Gateway auch als Container auf dem Swarm-Manager. Podman rootful und rootless offiziell unterstützt.
  Hosts-Liste „Hosts und Eingang“ mit Laufzeit, Mandant und Weg des Verkehrs.
- **Monitoring & Alarme (M32):** Verlauf von CPU, RAM, Disk, Netz und Neustarts pro Host und Container in der
  eigenen Datenbank (1 min für 48 h, 15 min für 30 Tage, 1 h für 1 Jahr), Tab „Verlauf“ im Container mit
  Ereignissen; Uptime-Checks (HTTP, TCP, TLS-Ablauf) mit optionalem zweitem Prüfpunkt über einen Agenten und Schutz
  vor internen Zielen; Vorfälle mit Bestätigen; Alarmregeln mit Schwelle, Dauer und Auflösungsmeldung über die
  vorhandenen Benachrichtigungskanäle, Ruhezeiten und Eskalation (Pro); öffentliche Statusseiten mit Atom-Feed;
  optionaler Export im Prometheus-Format (`/metrics` mit Bearer-Token, standardmäßig aus). Neue Rechte
  `monitoring:read` und `monitoring:manage`.
- **App-Vorlagen (M33):** signierter offizieller Katalog mit 12 Apps (Nextcloud, Gitea, Vaultwarden, Paperless-ngx,
  Immich, Uptime Kuma, PostgreSQL, Redis, Mosquitto, Home Assistant, Jellyfin, WordPress) mit den offiziellen Images
  der Hersteller; Formular aus den Parametern der Vorlage, erzeugte Geheimnisse, Volumes, Ressourcen, Domain-Vorschlag
  mit Routen-Login und optionaler Backup-Richtlinie; Installation als normaler Stack mit Revision; Hinweis und
  Vorschau bei neuen Vorlagen-Versionen. Eigene Kataloge aus Git pro Mandant (Pro), optional signiert; Format in
  `docs/app-vorlagen.md`.
- **Wildcard-Zertifikate (M36):** `*.domain` und `domain` für CON10ER Edge per DNS-01 auf drei Wegen: Zone im
  CON10ER-DNS, RFC 2136 mit eigenem TSIG-Schlüssel an einen DNS-Server des Kunden oder CNAME-Delegation von
  `_acme-challenge` (kein Anbieter-Token außerhalb von CON10ER); Live-Prüfung vor jedem Auftrag, Erneuerung 30 Tage
  vor Ablauf, Routen unter der Wildcard nutzen das Zertifikat automatisch. Mit GateControl als Eingang ein Hinweis
  auf dessen Erweiterung „DNS-01 für Routen-Zonen“.
- **Installationsskript:** `install.sh` (an jedem Release, in `SHA256SUMS` und signiert) prüft Docker und Compose,
  lädt `compose.yaml` mit Prüfsumme, legt `.env` mit eigenem Hauptschlüssel an (Rechte 600, nie überschrieben),
  startet und wartet auf den Healthcheck; erneuter Aufruf oder `--update` aktualisiert nach Bestätigung, ein
  Downgrade wird abgelehnt. `--edge` richtet CON10ER Edge auf 80/443 ein (im Container ohne Capabilities als
  Benutzer 65532), das HTTPS des Servers teilt sich die Ports mit Edge.
- **Assistent, MCP und REST:** Werkzeuge `tenant_*`, `four_eyes_*`, `license_*`, `ingress_*`, `edge_*`,
  `route_user_*`, `host_platforms`, `monitoring_*`, `uptime_*`, `alert_rule_*`, `incident_*`, `status_page_*`, `app_*`
  und `wildcard_*` mit denselben Rechten, Freigaben und Audit-Einträgen; der Assistent bleibt im Mandanten seines
  Tokens.
- Handbuch-Kapitel (Deutsch und Englisch) zu Mandanten, Vier-Augen-Freigaben, Lizenz und Editionen, CON10ER Edge
  und Routen-Login, Plattformen, Monitoring, Uptime-Checks, Alarmregeln und Statusseiten, App-Katalog und eigene
  Vorlagen, Wildcard-Zertifikate sowie Installation und Update mit `install.sh`.

### Geändert

- Hosts, Anmeldung (OIDC/LDAP), HTTPS, Updates, Registries, Scan-Richtlinien und Assistent-Einstellungen sind
  Plattform-Rechte; Bindungen ohne Umgebung gelten wie bisher global.
- Neue Hosts über der Grenze der Edition werden abgelehnt, bestehende bleiben. OIDC- und LDAP-Anbieter bleiben ohne
  Lizenz sichtbar und erhalten, die Anmeldung darüber steht dann nur Administratoren offen.
- Oberfläche nach den 0.4-Entwürfen: Seitenleiste mit Mandanten-Umschalter und den Punkten Apps, Monitoring und
  Mandanten, Kennzeichen PRO und PROVIDER an Funktionen der Editionen, Live-Hilfe und Assistent auf den neuen Seiten.

### Upgrade-Hinweise

- **Plattform-Administrator:** Wer bisher die Rolle Administrator hatte, wird Plattform-Administrator (globale
  Bindung) und sieht alle Mandanten. Alle bestehenden Hosts, Stacks, Benutzer und Einstellungen landen im Mandanten
  „Standard“; ohne weitere Mandanten ändert sich an der Bedienung nichts.
- **Vier-Augen:** Alle Regeln starten aus. Ausnahme: Wo bis 0.3.0 kritische Pläne des Assistenten zwei Personen
  brauchten (Standard), ist die Regel „Kritische Pläne des KI-Assistenten“ nach dem Update eingeschaltet, und alle,
  die bisher Pläne freigeben durften, dürfen Vier-Augen-Freigaben erteilen. Wer das nicht will, schaltet die Regel
  unter Einstellungen › Freigaben aus.
- **Lizenz:** Ohne Schlüssel läuft CON10ER als Community-Edition (3 Hosts). Bestehende Installationen mit mehr Hosts
  behalten alle Hosts, können aber keine neuen hinzufügen; eingerichtete Pro-Funktionen bleiben erhalten, lassen
  sich aber erst mit einer Lizenz wieder ändern. Den Schlüssel trägst du unter Einstellungen › Lizenz ein; ohne
  Internet die Lizenzdatei aus dem Kundenbereich hochladen. Erreichbar sein muss `activ8.dev` (Lizenz, Schlüssel,
  EOL-Datei).
- **Neue Umgebungsvariablen** (alle optional): `CON10ER_LICENSE_URL` (Standard `https://activ8.dev`),
  `CON10ER_SHOP_URL` (Standard `https://con10er.com`), `CON10ER_EDGE_HTTP_ADDR` (Standard `:80`),
  `CON10ER_EDGE_HTTPS_ADDR` (Standard `:443`), `CON10ER_EDGE_ACME_DIRECTORY`, `CON10ER_EDGE_SERVER_IPS`,
  `CON10ER_EDGE_KUBE_AGENT_IMAGE` und `CON10ER_APP_CATALOG_URL`; Beschreibung in `docs/konfiguration.md`.
- **CON10ER Edge und Ports:** Edge lauscht erst, wenn du ihn unter Domains › Eingang wählst. Dann braucht der Server
  die Ports 80 und 443 (bzw. `CON10ER_EDGE_HTTP_ADDR`/`_HTTPS_ADDR`) und die TCP-Ports der Routen: im Container
  veröffentlichen (`install.sh --edge` erledigt das), als Programm ohne root `CAP_NET_BIND_SERVICE` geben. Läuft
  das HTTPS des Servers selbst (M18) auf 443, teilen sich Server und Edge den Port. Für Domains auf Hosts, die nur per
  Docker-TCP angebunden sind, den Agenten installieren.
- **Agenten** auf 0.4.0 aktualisieren (Selbst-Update über den Tunnel oder neues Image): die Weiterleitung von Edge
  über die Agent-Verbindung und der zweite Prüfpunkt der Uptime-Checks brauchen den neuen Agenten.

## [0.3.0] – 2026-12

Dritte Vorabversion: Domains & Zertifikate (M25 bis M29, siehe `docs/konzept.md`, Abschnitt 12.2). Neue Migrationen
00029 bis 00034 laufen beim Start automatisch; vorher ein Backup anlegen.

### Hinzugefügt

- **GateControl als öffentlicher Eingang (M25, optional):** CON10ER verbindet sich mit einem GateControl-Server (Integrations-Token mit dem Recht „CON10ER-Integration“, Edition mit API-Tokens, HTTP- und TCP-Routen). Ohne GateControl bleiben Dienste intern erreichbar. Tab „GateControl“ unter Domains mit Verbindung, Lizenz, Gateway pro Host, Herkunft der Routen und Konflikten, Standards für neue Routen (HTTPS-Umleitung, HSTS, WAF) und Zugriffslog aus GateControl; „Jetzt abgleichen“. Vertrag: `docs/gatecontrol-vertrag.md`.
- **Gateway pro Host (M29):** Ein schlankes Container-Gateway (`gatecontrol-gateway-container`, von CON10ER gepinnt und ausgerollt) verbindet die Projektnetze mit GateControl – **Tunnel** (WireGuard, für Heimserver ohne feste IP), **Direkt** (mTLS auf einem Port, für VPS mit fester IP) oder **Lokal** (GateControl auf derselben Maschine). Automatische Kopplung, kein Docker-Socket, kein Host-Netz, minimale Rechte; Ziele per Docker-DNS (`<dienst>.<netz>`), Host-Guard gegen fremde Ziele. Assistent „Gateway einrichten“ mit Modus-Vorschlag, Live-Fortschritt, Firewall-Hinweis und Verbindungstest.
- **Routen und Zertifikate (M27):** Routen per Hostname, Pfad (optional mit Präfix-Entfernung) oder TCP-Port werden deklarativ mit GateControl abgeglichen; Domain, Ziel und Ports gehören CON10ER und sind in GateControl gesperrt, Schutz (Routen-Login, WAF, Geo, Rate-Limit) stellst du in GateControl ein. Zertifikate holt GateControl per HTTP-01 pro Hostname, auch „TLS durch GateControl“ für TCP-Dienste; Status, Ablaufwarnungen und „Erneut versuchen“ in CON10ER.
- **DNS (M28):** Pro Zone wählbar „Wildcard beim Anbieter“ (Cloudflare, Hetzner, INWX, IONOS, deSEC mit API-Token, Live-Prüfung, „Per API eintragen“) oder „CON10ER als DNS-Server“ mit eingebautem autoritativem DNS-Server (Einträge aus Projekten und manuell, Zonentransfer mit TSIG und NOTIFY, kein offener Resolver, Ratenbegrenzung). Alle Einträge zeigen auf die IP von GateControl. Geführter Assistent „DNS einrichten“ mit Live-Prüfung; neue Rechte `dns:read` und `dns:manage`; `CON10ER_DNS`, `CON10ER_DNS_LISTEN`. DynDNS nur noch, wenn GateControl selbst eine wechselnde IP hat.
- **Domains pro Projekt (M26):** Einem Stack eine Domain geben – CON10ER schlägt pro Dienst Hauptdomain, Subdomain, Pfad, TCP-Port oder „nur intern“ vor (mit Begründung aus Image, Ports und compose.yaml), legt die Routen in GateControl an, entfernt nicht mehr nötige Host-Ports in einer neuen Revision, prüft die DNS-Einträge live und zeigt den Zertifikatsstand. Tab „Domains“ im Stack, „Domain zuweisen“, Domain-Spalte in der Stackliste, REST-API `/stacks/{id}/domains`.
- **Assistent, MCP und REST:** Werkzeuge `gatecontrol_*`, `gateway_*`, `route_*`, `certificate_*`, `dns_*` und `domains_propose`/`domains_apply` (als Plan mit DU-Schritten, etwa für das Token oder fehlende DNS-Einträge). Assistent-Konten bleiben über REST nur lesend.
- Handbuch-Kapitel „GateControl anbinden“, „Gateway pro Host“, „Heimserver ohne feste IP“, „Zertifikate“, „Probleme und Konflikte“ und „DNS“ (Deutsch und Englisch); Bedrohungsmodell um GateControl und Gateways ergänzt.

### Geändert

- Rechte `proxy:read`/`proxy:manage` steuern jetzt GateControl, Gateways und Routen.
- SQLite-Schreibtransaktionen nehmen die Sperre beim Beginn (`_txlock=immediate`), damit unter Last keine Audit-Einträge verloren gehen. Audit-Einträge und das Ende von Terminal-Sitzungen werden bei belegter Datenbank erneut versucht, Fehler landen im Log.
- Host-Terminal: Das Sitzungsende wird sofort gespeichert, nicht erst nach dem Verbindungsabbau zum Agenten (der bis zu 10 s dauern konnte, solange der Agent den Hilfscontainer noch startete).
- `POST /jobs` liefert den Job immer im Zustand `queued`, auch wenn ein Worker ihn schon übernommen hat.

## [0.2.0] – 2026-12

Zweite Vorabversion mit den Meilensteinen M12 bis M24 (siehe `docs/konzept.md`, Abschnitt 12.1). Neue Migrationen
00016 bis 00027 laufen beim Start automatisch; vorher ein Backup anlegen (siehe `docs/upgrade.md`).

### Hinzugefügt

- **Rolle „Assistent“:** verwaltet jetzt auch Backups (inkl. Wiederherstellung), Zeitpläne und Jobs, Git, Registries, Scan-Richtlinien, Benachrichtigungen, Hosts, HTTPS und Updates (Migration 00028); Zugriffsverwaltung, Terminal, Dateien und Secret-Werte bleiben ausgeschlossen.
- **Oberfläche:** Swarm, Kubernetes und Seitenleiste nach den 0.2-Entwürfen: Benutzerblock unten in der Seitenleiste (Jobs, Freigaben, Benachrichtigungen, Git-Zugangsdaten und Zugriff im Benutzermenü), „Alle Umgebungen · n“, Services und Workloads in der Reihenfolge der Stacks bzw. nach Art und Namespace, kompakter Kubernetes-Diff mit YAML-Pfaden.
- **Oberfläche:** an die Mockups angeglichen: einheitliche Dialoge, Seitenköpfe und Breadcrumbs; Host-Filter mit Labels nur bei Bedarf, kompakte Host-Karten neben dem Editor; „Host hinzufügen“ kompakt bei angedockter Hilfe; Assistent mit Listen/Kursiv, Angebot „Plan erstellen“ unter Handbuch-Antworten und passender rechter Spalte; behoben: Wartungsfenster-Vorschau ignorierte Host-Labels, Podman-Agenten wurden unter Updates als Docker angezeigt.
- **Werkzeug-Abdeckung (M24):** Der KI-Assistent (Chat und MCP) kann jetzt fast alles verwalten, was die API kann – Backup-Ziele (auch SFTP) und Richtlinien, Registries, Scan-Richtlinien und Ausnahmen, Zeitpläne, Benachrichtigungen, Git, Hosts, HTTPS- und Update-Einstellungen –, mit denselben Freigaben, Limits und Audit-Einträgen. Schritte, die nur ein Mensch erledigen darf (Fingerprint bestätigen, Secret eintragen, Agent einrichten), stehen im Plan als „DU“; der Plan wartet dort und läuft danach weiter. Secrets in Plänen werden versiegelt. Das Werkzeug-Inventar steht in `docs/assistent-werkzeuge.md`.
- **Docker Swarm (M21):** Swarms über einen Manager-Node per Agent, Socket oder TCP mit TLS anbinden; die Seitenleiste folgt der Laufzeit der gewählten Umgebung (Swarm: Services, Stacks, Nodes, Netzwerke, Configs & Secrets; Backups und Schwachstellen „nur Docker“); Services skalieren, Image aktualisieren, zurückrollen, pausierte Updates fortsetzen, Tasks und Live-Logs; Node-Verfügbarkeit Active/Pause/Drain; Stacks mit `docker stack deploy` inkl. Editor und Revisionen; Overlay-Netzwerke, Configs und Secrets; neue Rechte `swarm:read`/`swarm:manage`, Audit und Werkzeuge für Assistent und MCP.
- **Kubernetes (M22):** Cluster per API-Server mit Dienstkonto-Token oder per Kubeconfig anbinden (alle oder ausgewählte Namespaces, Verbindungstest mit Rechteprüfung, RBAC-Datei). Neue Seiten Workloads, Pods, Services & Ingress, ConfigMaps & Secrets und Nodes; Pods mit Status (auch CrashLoopBackOff), Restarts und letztem Abbruch; Neustart, Skalieren, YAML, Live-Logs und Terminal (aufgezeichnet, im Audit-Log). „Manifest anwenden“ mit server-seitigem Dry-Run, Diff, server-seitigem Apply (Feldverwalter `con10er`) und Warten auf den Rollout. Werkzeuge für Assistent und MCP. Backups und Scans bleiben Docker vorbehalten.
- **Laufzeiten (M20):** Hosts lassen sich jetzt auch per Docker-TCP mit TLS (ohne Agent) und mit Podman anbinden – über den Agenten, den Podman-Socket auf dem Server oder TCP mit TLS. Die Laufzeit wird automatisch erkannt; neue Seite „Host hinzufügen“ mit Verbindungstest, Listenansicht der Hosts mit Laufzeit-Badges und Laufzeit-Filter. Zugangsdaten werden verschlüsselt gespeichert; Podman ab 4.1.
- **Handbuch (M23):** Integriertes Handbuch auf Deutsch und Englisch mit 12 Kapiteln (Erste Schritte bis Glossar), eingebettet in den Server: Seiten `/handbook` mit Kapiteln, Artikeln, Diagrammen und Druckansicht, Volltextsuche mit markierten Treffern, Glossar und Synonymen, Treffer auch in der Befehlspalette, Hilfe-Panel mit „?“-Knöpfen und „Hilfe zu dieser Seite“, Taste `?` für die Hilfe zur aktuellen Seite. Neue Werkzeuge `handbook.search` und `handbook.read` für Chat und MCP; der Assistent nennt Quellen, im Chat als nummerierte Verweise mit Links. API: `/api/v1/handbook`.
- **HTTPS im Server (M18):** CON10ER kann TLS selbst übernehmen – mit eigenem Zertifikat (Upload oder Dateipfade) oder automatisch per ACME/Let’s Encrypt (HTTP-01, Staging oder eigene ACME-URL, Erneuerung 30 Tage vor Ablauf, „Jetzt erneuern“, Prüfung von Port 80), mit 308-Weiterleitung, optionalem HSTS, TLS 1.2+ und Zertifikatsdetails samt Verlauf. Einstellbar unter Einstellungen → Server & TLS oder fest per `CON10ER_TLS_*`; HTTP auf `CON10ER_LISTEN`, Reverse-Proxys und der Agenten-Tunnel bleiben unverändert.
- **Selbst-Update (M19):** Prüfung der GitHub-Releases (Kanal stabil oder Vorabversionen, täglich, Benachrichtigung `system.update_available`) mit Changelog-Auszug; vor jeder Installation Prüfung der keylosen cosign-Signatur des Release-Workflows. Container werden über einen Hilfscontainer mit gleichen Einstellungen ersetzt und bei fehlschlagendem Healthcheck zurückgerollt, Binaries atomar ersetzt und neu gestartet, optional mit Datenbank-Backup vorher. Agenten aktualisieren sich über den Tunnel selbst. Neues Recht `system:update`.
- **Handbuch:** Podman und Docker-TCP mit TLS vollständig beschrieben; „Host hinzufügen“ und die lokale Umgebung „dieser Server“ in allen Artikeln auf den neuen Stand gebracht; Codex-Anbindung nach der aktuellen Codex-Dokumentation.
- **Stack-Editor (M16):** Die grafische Ansicht ist bearbeitbar: Dienste, Volumes und Netzwerke hinzufügen, Image, Ports, Umgebung, Volumes, Netzwerke, Abhängigkeiten und Neustart-Richtlinie im Inspektor ändern, Knoten frei anordnen (Position wird pro Stack gespeichert). Änderungen gehen direkt in die compose.yaml, Kommentare, Reihenfolge und Formatierung bleiben erhalten. Neu: „Ins Repository übernehmen“ schreibt den Entwurf als Commit direkt auf den Branch oder als neuen Branch mit Pull Request (GitHub, Gitea/Forgejo) bzw. Merge Request (GitLab), auf Wunsch als Entwurf und mit Deploy nach dem Merge. Geschützte Branches und fehlende Schreibrechte werden vorher angezeigt. Auditiert als `git.writeback` und `git.request.merged`.
- **KI-Assistent (M13):** Pläne lassen sich schrittweise freigeben und für ein Wartungsfenster oder einen eigenen Zeitpunkt einplanen (Verschieben, Abbrechen, Verfall nach dem Fenster). Neu sind ein Tageslimit für Aktionen, ein automatisches Backup vor Änderungen und ein Healthcheck mit Zurückrollen nach Deploys. Die Einstellungen sind in Verbindung, Freigabe-Stufen, Ausführungsregeln, Werkzeuge und Not-Aus gegliedert. Die Regeln gelten für MCP, Chat und API gleich.
- **Host-Labels (M14):** Standort und Labels (`schlüssel=wert` oder Tag) pro Umgebung, Filterleiste auf der Hosts-Seite mit Standort und Laufzeit, Filter optional auch in der Seitenleiste; Labels gelten auch als Geltungsbereich für Scan-Richtlinien und Registry-Zugangsdaten.
- **Scan-Richtlinien (M17):** Deploys je Stack, Label oder Standard nur anzeigen, warnen oder blockieren (Critical mit/ohne Fix, High ab N Befunden), Neu-Scan vor dem Deploy, Ausnahmen mit Begründung und Ablaufdatum, Übergehen nur mit Begründung (Recht `scan:override`, im Audit-Log); gilt auch für API, MCP, Git-Webhooks und Auto-Deploy.
- **Registry-Zugangsdaten (M17):** verschlüsselt, für Pulls (Compose, Image laden), Scanner und Update-Prüfung, mit Label-Geltung, eigener CA und Login-Test (Recht `registry:manage`).
- **Backups (M12, M15):** Die eigene Datenbank lässt sich als eingebaute Quelle „CON10ER-Datenbank“ mit Richtlinie, Zeitplan und Aufbewahrung sichern (SQLite online per `VACUUM INTO`, PostgreSQL per `pg_dump --format=custom`), mit Wiederherstellungs-Anleitung für Container, Binary und systemd und automatischer Sicherung vor Updates. Neu sind SFTP-Ziele mit eigenem SSH-Schlüssel und bestätigtem Host-Schlüssel (Warnung bei Änderung), Bind-Mounts von Stacks als Quelle, die Belegung der Ziele sowie eine neu gestaltete Backups-Seite mit Kennzahlen.

### Geändert

- **Release-Signaturen:** Images, SBOM-Attestations und Binaries werden mit cosign 3 im Sigstore-Bundle-Format
  signiert. Zum Prüfen wird cosign 3 benötigt; für 0.1.0 siehe den Hinweis in `docs/release-verifizierung.md`.

### Sicherheit

- Assistent-Konten ändern über die REST-API nichts mehr direkt: Außer Lesen sind nur `POST /approvals` und `POST /approvals/{id}/cancel` erlaubt; jede Änderung läuft als Plan mit Freigabe (vorher konnten Tokens solcher Konten Änderungen an der Freigabe vorbei ausführen).

## [0.1.0] – 2026-12

Erste Vorabversion. Sie fasst die Meilensteine M1 bis M11 zusammen. Bis Version 1.0 können sich
Konfiguration, API und Datenbankschema noch inkompatibel ändern; Hinweise dazu stehen jeweils hier.

### Hinzugefügt

- **Grundlagen und Einzel-Host (M1):** lokale Benutzer mit Argon2id-Passwörtern und serverseitigen Sitzungen,
  vordefinierte Rollen, Audit-Log mit Hash-Kette und Integritätsprüfung, lokaler Docker-Host, Container-Liste und
  -Aktionen, Live-Logs, Weboberfläche (SvelteKit) und OpenAPI-beschriebene REST-API, SQLite oder PostgreSQL.
- **Mehrere Hosts (M2):** `con10er-agent` mit ausgehender WebSocket-Verbindung und gegenseitig geprüftem TLS 1.3
  über eine interne CA, Registrierung per Einmal-Token und CA-Fingerabdruck, Docker-API-Allowlist im Agenten,
  Host- und Container-Statistiken, Web-Terminal in Containern mit Aufzeichnung.
- **Stacks (M3):** Compose-Stacks mit Entwurf, Prüfung und Warnungen bei riskanten Optionen, Deploy-Vorschau,
  Revisionen und Rollback, verschlüsselte Stack-Secrets; Listen für Images, Netzwerke und Volumes.
- **Zugriffskontrolle (M4):** RBAC mit eigenen Rollen, Gruppen und Rollenbindungen pro Umgebung, Dienstkonten und
  API-Tokens mit Ablauf und Berechtigungs-Einschränkung, TOTP, WebAuthn/Passkeys (auch passwortlos),
  Wiederherstellungscodes, 2FA-Pflicht pro Rolle, Step-up-Bestätigung, abgesichertes Host-Terminal und optionale
  Sperre privilegierter Container im Agenten.
- **Git (M5):** Stacks aus Git-Repositories (HTTPS-Token oder SSH-Deploy-Key), Abgleich mit Schutz lokaler
  Änderungen, Webhooks für GitHub, GitLab, Gitea/Forgejo und generisch mit HMAC, Polling und Auto-Deploy.
- **Jobs und Scans (M6):** persistente Job-Warteschlange mit Wiederholungen, Zeitpläne (Cron mit Zeitzone und
  Jitter), Schwachstellen-Scans mit Grype oder Trivy, Prüfung auf Image-Updates, Auto-Update von Stacks, Aufräumen,
  Befehle in Containern, Benachrichtigungen (Webhook, ntfy, Gotify, Slack, Discord, Teams, Matrix, E-Mail) mit Regeln.
- **Backups (M7):** Sicherung von Volumes und Stacks mit restic auf lokale Verzeichnisse, S3, Backblaze B2 oder
  restic-REST-Server; Richtlinien mit Hooks und Aufbewahrung, Snapshots durchsuchen und wiederherstellen.
- **Dateien (M8):** Datei-Browser für Container und Volumes mit Editor, Upload, Download als `tar.gz`, Anlegen,
  Umbenennen und Löschen.
- **KI-Assistent (M9, optional):** Freigabe-System für Änderungen (Pläne mit Diff, Stufen, Vier-Augen-Prinzip,
  Ablauf), MCP-Server unter `/mcp` für Dienstkonten, eingebauter Chat mit einer Anthropic-kompatiblen API und Not-Aus.
- **Enterprise-Login (M10):** OpenID Connect (mehrere Anbieter, Authorization Code mit PKCE) und LDAP/Active
  Directory, Anlage von Konten bei der ersten Anmeldung, Gruppenzuordnung auf Rollen und lokale Gruppen, serverweite
  2FA-Pflicht.
- **Release-Vorbereitung (M11):**
  - Signierte Releases: Multi-Arch-Images `ghcr.io/callmetechie/con10er` und `ghcr.io/callmetechie/con10er-agent`
    (`amd64`, `arm64`) mit keyloser cosign-Signatur, SBOM (SPDX) als Attestation und Build-Provenienz; signierte
    Binaries mit Prüfsummen.
  - `con10er-server -healthcheck` und `HEALTHCHECK` im Server-Image.
  - Betriebsdokumentation: Installation, Konfigurationsreferenz, Reverse-Proxy, Datensicherung, Upgrade,
    Härtungs-Checkliste, Threat-Model, Release-Verifizierung.
  - Tests für den Upgrade-Pfad: schrittweise Migration einer leeren Datenbank, Upgrade einer älteren Datenbank mit
    Daten, gleiche Migrationen für SQLite und PostgreSQL.
- **Oberfläche nach den Entwürfen:** Kopfzeile mit Suche und Befehlspalette (Strg/⌘ K), Freigabe-Glocke und
  Sprachumschalter Deutsch/Englisch; Seitenleiste mit Host-Auswahl, Zählern und Status des Assistenten; Dashboard
  mit Kacheln, CPU/RAM-Verlauf (24 h, 7 und 30 Tage), Aufmerksamkeitsliste und letzter Aktivität; neu gestaltete
  Seiten für Container, Container-Detail, Stack-Editor (Diff, Formatieren, Deploy-Vorschau pro Dienst, „Neu
  erstellen“), Hosts mit Registrierung auf der Seite, Assistent und Assistent-Einstellungen. Deutsche Texte duzen.
- **Härtung:** HSTS (nur bei HTTPS) und `Cross-Origin-Resource-Policy`, API-Anfragen auf 4 MiB begrenzt,
  Ratenbegrenzung für Step-up-2FA, Passwortänderung und das Abschalten von TOTP, gedrosselte Agent-Registrierung,
  Start mit schreibgeschütztem Root-Dateisystem.
- **Upgrade-Pfad:** Migrationen beim Start, auf PostgreSQL unter einer Advisory-Sperre; der Server verweigert den
  Start, wenn das Datenbankschema neuer ist als die eigene Version.

### Sicherheit

- Siehe [Threat-Model](docs/threat-model.md) für Vertrauensgrenzen, Gegenmaßnahmen und bekannte Grenzen.

[Unreleased]: https://github.com/CallMeTechie/CON10ER/compare/v0.15.0...HEAD
[0.15.0]: https://github.com/CallMeTechie/CON10ER/compare/v0.14.1...v0.15.0
[0.14.1]: https://github.com/CallMeTechie/CON10ER/compare/v0.13.2...v0.14.1
[0.14.0]: https://github.com/CallMeTechie/CON10ER/compare/v0.13.2...v0.14.1
[0.13.2]: https://github.com/CallMeTechie/CON10ER/compare/v0.13.1...v0.13.2
[0.13.1]: https://github.com/CallMeTechie/CON10ER/compare/v0.13.0...v0.13.1
[0.13.0]: https://github.com/CallMeTechie/CON10ER/compare/v0.12.0...v0.13.0
[0.12.0]: https://github.com/CallMeTechie/CON10ER/compare/v0.11.0...v0.12.0
[0.11.0]: https://github.com/CallMeTechie/CON10ER/compare/v0.10.2...v0.11.0
[0.10.2]: https://github.com/CallMeTechie/CON10ER/compare/v0.10.1...v0.10.2
[0.10.1]: https://github.com/CallMeTechie/CON10ER/compare/v0.10.0...v0.10.1
[0.10.0]: https://github.com/CallMeTechie/CON10ER/compare/v0.9.0...v0.10.0
[0.9.0]: https://github.com/CallMeTechie/CON10ER/compare/v0.8.1...v0.9.0
[0.8.1]: https://github.com/CallMeTechie/CON10ER/compare/v0.8.0...v0.8.1
[0.8.0]: https://github.com/CallMeTechie/CON10ER/compare/v0.7.2...v0.8.0
[0.7.2]: https://github.com/CallMeTechie/CON10ER/compare/v0.7.1...v0.7.2
[0.7.1]: https://github.com/CallMeTechie/CON10ER/compare/v0.7.0...v0.7.1
[0.7.0]: https://github.com/CallMeTechie/CON10ER/compare/v0.6.1...v0.7.0
[0.6.1]: https://github.com/CallMeTechie/CON10ER/compare/v0.6.0...v0.6.1
[0.6.0]: https://github.com/CallMeTechie/CON10ER/compare/v0.5.0...v0.6.0
[0.5.0]: https://github.com/CallMeTechie/CON10ER/compare/v0.4.3...v0.5.0
[0.4.3]: https://github.com/CallMeTechie/CON10ER/compare/v0.4.2...v0.4.3
[0.4.2]: https://github.com/CallMeTechie/CON10ER/compare/v0.4.1...v0.4.2
[0.4.1]: https://github.com/CallMeTechie/CON10ER/compare/v0.4.0...v0.4.1
[0.4.0]: https://github.com/CallMeTechie/CON10ER/compare/v0.3.0...v0.4.0
[0.3.0]: https://github.com/CallMeTechie/CON10ER/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/CallMeTechie/CON10ER/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/CallMeTechie/CON10ER/releases/tag/v0.1.0
