---
title: Der eingebaute Proxy
summary: Ein Proxy pro Host nimmt Ports 80 und 443 an und leitet jede Domain an den richtigen Container weiter, ohne dass die Container eigene Ports brauchen.
order: 10
related: [domains/zertifikate, domains/oberflaeche, domains/probleme]
open_in: /domains/proxy
open_in_label: Proxy
keywords: [proxy, reverse proxy, traefik, domain, hostname, route, port 80, port 443, basic auth, ip-freigabe, hsts, umleitung, zugriffslog, tcp, sni]
updated: 0.3.0
questions: Wie mache ich einen Container unter einer Domain erreichbar? | Brauchen meine Container noch Ports auf dem Host? | Wie schütze ich eine Seite mit Passwort?
---

## Was der Proxy macht {#was}

Ohne Proxy bekommt jeder Container, der von außen erreichbar sein soll, einen eigenen Port auf dem Host, etwa `8080` oder `3000`. Das ist unübersichtlich, und jede Anwendung muss sich selbst um HTTPS kümmern.

Mit dem **eingebauten Proxy** läuft auf jedem Host genau ein Programm, das die Ports **80** (HTTP) und **443** (HTTPS) annimmt. Es schaut, welche Domain im Browser steht, und reicht die Anfrage an den passenden Container weiter. Die Container brauchen dafür **keine Ports auf dem Host**: Der Proxy tritt den Netzwerken der Projekte bei und spricht die Container dort direkt an.

CON10ER richtet den Proxy für dich ein und hält ihn aktuell. Unter der Haube ist das **Traefik** in einer festen, geprüften Version. Du musst Traefik aber nicht kennen: Alles stellst du in CON10ER ein. [In CON10ER öffnen: Proxy](app:/domains/proxy)

## Proxy auf einem Host einrichten {#einrichten}

1. Öffne **Domains → Proxy**. Jeder Host hat eine Karte.
2. Klicke bei einem Host ohne Proxy auf **Proxy einrichten**.
3. Lass die Ports auf **80** und **443**, außer dort läuft schon ein anderer Webserver.
4. Speichere. Nach wenigen Sekunden steht die Karte auf **Läuft**.

Legst du eine Domain auf einem Host an, auf dem noch kein Proxy läuft, startet CON10ER ihn automatisch mit 80 und 443.

Der Proxy läuft als Container `con10er-proxy` mit dem Volume `con10er-proxy-data` (dort liegen auch die Zertifikate). Er bekommt **keinen** Zugriff auf den Docker-Socket. CON10ER schreibt seine Konfiguration über die Docker-Verbindung, die es ohnehin zum Host hat; das klappt genauso über den Agenten und über Docker-TCP. Podman funktioniert wie Docker.

Auf einem **Swarm** läuft der Proxy als Service mit einer Instanz auf dem Manager, mit dem CON10ER verbunden ist. Die Ports veröffentlicht der Swarm über sein Ingress-Netz, also auf allen Nodes. Für Kubernetes gibt es keinen eingebauten Proxy; dort übernimmt das ein Ingress.

## Eine Domain anlegen {#domain}

1. Öffne **Domains** und klicke auf **+ Domain hinzufügen**. [In CON10ER öffnen: Domains](app:/domains)
2. Wähle den **Proxy-Host**, also den Host, auf dem der Container läuft.
3. Trage den **Hostnamen** ein, zum Beispiel `shop.example.de`. Optional einen **Pfad** wie `/api`, wenn nur ein Teil der Seite zu diesem Container gehört.
4. Wähle als **Ziel** das Projekt (den Stack), den Dienst und den Port **im Container**, zum Beispiel `web` und `8080`.
5. Speichere. Der Proxy übernimmt die Änderung nach wenigen Sekunden, ohne Neustart.

Damit die Domain aus dem Internet erreichbar ist, muss ihr DNS-Eintrag auf die öffentliche IP des Hosts zeigen. Wie das geht, steht im Kapitel zu DNS.

Läuft der Dienst gerade nicht, antwortet der Proxy mit **503** und die Übersicht zeigt „Ziel läuft nicht“. Startet der Container wieder, findet ihn der Proxy von selbst.

## Nicht-HTTP-Dienste (TCP) {#tcp}

Für Dienste, die kein HTTP sprechen, zum Beispiel MQTT, eine Datenbank oder SSH für Git, legst du eine **TCP-Route** an. Sie bekommt einen eigenen **Eingangsport** auf dem Host, etwa `8883`.

- **Mit TLS:** Der Proxy entschlüsselt die Verbindung mit einem Zertifikat für den Hostnamen und unterscheidet mehrere Dienste am selben Port anhand des Namens (SNI).
- **Ohne TLS** (zum Beispiel SSH): Der Proxy reicht die Verbindung unverändert durch. Ein Port gehört dann genau einer Route.

## Standards und Schutz pro Route {#schutz}

Unter **Standards für alle Routen** stellst du ein, was für jede Domain gilt:

- **HTTP auf HTTPS umleiten:** Wer `http://` aufruft, landet dauerhaft auf `https://`. Anfragen von Let’s Encrypt zur Prüfung sind ausgenommen.
- **HSTS:** Der Browser merkt sich sechs Monate lang, dass die Seite nur per HTTPS geht.
- **Sicherheits-Header:** schützen gegen das Einbetten in fremde Seiten und gegen falsch erkannte Dateitypen.
- **Max. Upload:** größere Anfragen lehnt der Proxy ab (0 heißt unbegrenzt).
- **Zugriffslogs aufbewahren:** wie weit zurück das Log angezeigt wird.

Pro Domain kannst du zusätzlich einstellen:

- **Basic Auth:** Benutzer und Passwort, bevor die Seite erscheint. CON10ER speichert nur einen Hash, verschlüsselt.
- **IP-Freigabe:** nur bestimmte Adressen oder Netze wie `10.0.0.0/8` dürfen zugreifen, alle anderen bekommen **403**.
- **Ziel spricht HTTPS:** wenn der Container selbst nur HTTPS anbietet.

## Zugriffslog {#log}

Unten auf der Seite **Proxy** läuft das **Zugriffslog** live mit: Uhrzeit, Status, Domain, Anfrage, Ziel und Dauer. Mit dem Filter siehst du nur die Anfragen eines Projekts. Die Zahl **Anfragen / min** auf jeder Karte zählt die Anfragen der letzten Minute.

Die Farben helfen beim Lesen: grün heißt erfolgreich, gelb eine Anmeldung fehlt oder die Seite gibt es nicht, rot ein Fehler oder eine gesperrte IP.
