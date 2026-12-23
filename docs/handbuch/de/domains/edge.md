---
title: CON10ER Edge
summary: Der eingebaute Eingang im CON10ER-Server – Ports und Firewall, eigene IPs der Mandanten, Weiterleitung über den Agenten, Zertifikate, Schutz und Fehlersuche.
order: 41
related: [domains/eingang, domains/routen-login, mandanten/eigene-ip, domains/routen]
open_in: /domains/ingress
open_in_label: Domains › Eingang
keywords: [edge, con10er edge, reverse-proxy, firewall, port 80, port 443, acme, lets encrypt, http-01, zertifikat, agent, proxy-stream, docker-tcp, hsts, rate-limit, zugriffslog, port belegt, ipv6, docker-netz, unbekannter name, hier läuft nichts, 404]
updated: 0.11.0
questions: Welche Ports muss ich freigeben? | Warum braucht mein Host den Agenten? | Warum bekommt meine Domain kein Zertifikat? | Was bedeutet „Port belegt“? | Warum steht dort „Hier läuft nichts“? | Warum haben alle IPv6-Besucher dieselbe Adresse?
---

CON10ER Edge ist ein Reverse-Proxy im CON10ER-Server selbst. Er nimmt HTTP und HTTPS auf Port 80/443 sowie die TCP-Ports der Routen an und leitet sie an die Dienste der Projekte weiter. Es läuft kein zusätzlicher Container und kein Proxy pro Host.

## Ports und Firewall {#ports}

| Port | Zweck |
|---|---|
| 80/TCP | HTTP, Weiterleitung auf HTTPS und die Prüfung von Let’s Encrypt (HTTP-01) |
| 443/TCP | HTTPS mit einem Zertifikat pro Hostname |
| Eingangsports der TCP-Routen | z. B. 2222 für Git über SSH |

Gib diese Ports in der Firewall des Servers und beim Anbieter frei. Die Ports stellst du mit `CON10ER_EDGE_HTTP_ADDR` (Standard `:80`) und `CON10ER_EDGE_HTTPS_ADDR` (Standard `:443`) ein. Im Container (Benutzer 65532) erlaubt Docker Ports unter 1024 im Netz des Containers ohnehin (`net.ipv4.ip_unprivileged_port_start=0`); mit `install.sh --edge` lauscht Edge im Container auf 80/443 und der Server veröffentlicht seine Ports 80/443 dorthin, siehe [Installation](hb:erste-schritte/installation#edge). Läuft CON10ER als Programm ohne root, braucht der Prozess die Berechtigung für Ports unter 1024 (`CAP_NET_BIND_SERVICE`, z. B. `AmbientCapabilities=CAP_NET_BIND_SERVICE` in systemd).

Nutzt das eigene HTTPS von CON10ER dieselben Ports (mit `install.sh --edge` sind 443 und 80 vorbelegt), teilen sich beide die Ports: Edge beantwortet die Hostnamen seiner Routen, die Namen von CON10ER selbst gehen an die Oberfläche. Die Oberfläche kann zusätzlich eine Edge-Route sein (Ziel „CON10ER-Oberfläche“).

## Unbekannte Namen {#unbekannte-namen}

Jeder Name, dessen DNS auf den Server zeigt, landet bei Edge, egal wer ihn eingerichtet hat. Hat ein Name keine Route, zeigt Edge eine schlichte Seite „Hier läuft nichts“ (404), ohne Weiterleitung auf HTTPS. Gibt es für den Namen kein passendes Zertifikat, lehnt Edge die HTTPS-Verbindung ab (`unrecognized_name`). Auch eine gelöschte App zeigt danach diese Seite.

Die Oberfläche und die API erreichst du über Edge unter:

- der öffentlichen Adresse (`CON10ER_PUBLIC_URL`),
- den Domains des Let’s-Encrypt-Zertifikats des Servers bzw. den Namen deines eigenen Zertifikats (Wildcards zählen nicht),
- den **weiteren Adressen der Oberfläche**, die du unter **Domains › Eingang › Ändern** einträgst,
- IP-Adressen, `localhost` und Namen im Heimnetz (ohne Punkt oder mit `.local`, `.lan`, `.home`, `.home.arpa`, `.internal`, `.intranet`, `.localdomain`, `.fritz.box`).

Unter jedem Namen erreichbar bleiben die Verbindungen der Agenten, die Prüfung von Let’s Encrypt, `/healthz` und `/readyz`, über HTTPS auch Git-Webhooks. Ist noch keine öffentliche Adresse bekannt, etwa bei der Ersteinrichtung, führt weiterhin jeder Name ohne Route zur Oberfläche; unter **Domains › Eingang** steht dann ein Hinweis.

> [!TIPP]
> Änderst du `CON10ER_PUBLIC_URL`, bleibt der alte Name als weitere Adresse eingetragen, damit sich niemand aussperrt. Brauchst du ihn nicht mehr, entferne ihn dort. Kommst du unter keinem Namen mehr hinein, hilft immer der direkte Port 8080 (oder ein [SSH-Tunnel](hb:erste-schritte/installation#nur-lokal) dorthin).

## IP-Adressen und Mandanten {#ips}

Edge hört auf der Adresse des Servers und auf jeder eigenen IP eines Mandanten (**Einstellungen › Server › Netzwerk**). Routen eines Mandanten mit eigener IP antworten **nur** auf dessen IP; Routen des Mandanten „Standard“ und von Mandanten ohne eigene IP antworten auf der Adresse des Servers. TCP-Ports gelten pro IP: Zwei Mandanten mit eigener IP können beide Port 2222 nutzen. Welche Server-Adressen Edge bindet, legst du bei Bedarf mit `CON10ER_EDGE_SERVER_IPS` fest.

Die Spalte **Port 80/443** unter Einstellungen › Server › Netzwerk zeigt, ob Edge auf der Adresse antwortet. Geprüft wird vom Server aus; ob die Adresse auch aus dem Internet erreichbar ist, hängt zusätzlich von der Firewall des Anbieters ab.

## IPv6 und echte Adressen {#ipv6}

Docker veröffentlicht Ports auch auf IPv6. Hat der Container von CON10ER selbst keine IPv6-Adresse, nimmt ein Hilfsprozess von Docker die Verbindungen an, und alle IPv6-Besucher kommen mit derselben Adresse an, der des Docker-Netzes (z. B. `172.18.0.1`). Edge kann sie dann nicht unterscheiden:

- Rate-Limits und Anmeldesperren gelten für alle IPv6-Besucher zusammen. Lesende Anfragen an Routen bekommen deshalb zusammen das Zehnfache des Limits; alles, womit man Passwörter probieren könnte, bleibt beim normalen Limit.
- Zugriffslog und Audit-Log zeigen nur die Adresse des Docker-Netzes.
- IP-Freigaben prüfen ebenfalls nur diese Adresse. Gib keine Docker-Netze (`172.16.0.0/12`) frei, solange das so ist, und trage sie nicht in `CON10ER_TRUSTED_PROXIES` ein.

Kommen solche Anfragen an, steht unter **Domains › Eingang** ein Hinweis. So behebst du es:

```bash Terminal
curl -fsSL https://con10er.com/install.sh | sh -s -- --update --ipv6
```

Das Skript hängt CON10ER zusätzlich an ein eigenes Docker-Netz mit IPv6 (`compose.ipv6.yaml`). Nötig sind Docker ab Version 28 und IPv6 auf dem Server; der Docker-Dienst startet nicht neu. CON10ER selbst startet neu, das dauert wenige Sekunden. Das bisherige Netz bleibt, wie es ist, andere Container darin laufen weiter. Kann Docker es nicht, ändert das Skript nichts. Zurück geht es mit `--no-ipv6`. Bei neuen Installationen macht das Skript das von selbst.

> [!HINWEIS]
> Mit IPv6 findet CON10ER auch die öffentliche IPv6-Adresse des Servers und trägt sie als AAAA in DNS-Zonen ein, die es selbst pflegt. Gib deshalb vorher die Ports 80 und 443 auch für IPv6 in der Firewall frei.

Ohne das Skript legst du die Datei selbst an und ergänzt sie in der `.env` unter `COMPOSE_FILE`, siehe [Installation](https://github.com/CallMeTechie/CON10ER/blob/main/docs/installation.md#ipv6). Ändere nicht das vorhandene Netz in `compose.yaml`: Docker Compose müsste es neu anlegen, und solange andere Container daran hängen, bliebe CON10ER gestoppt.

## Weiterleitung zu den Diensten {#agent}

- **Dienste auf dem Host von CON10ER** erreicht Edge direkt über die Container-IP im Projektnetz.
- **Dienste auf anderen Hosts** erreicht Edge über die **bestehende Agent-Verbindung**: Der Agent löst `<dienst>.<netz>` über die Docker-API auf und verbindet sich. Es wird kein Port auf dem Host veröffentlicht.
- **Hosts nur per Docker-TCP ohne Agent** brauchen für Domains den Agenten; ihre Routen zeigen „Braucht Agent“.
- Ein älterer Agent ohne Proxy-Stream zeigt „Agent aktualisieren“.

Edge und Agent verbinden sich nur mit Container-Adressen in Projektnetzen – nie mit dem Host selbst, Loopback- oder Metadaten-Adressen.

## Zertifikate {#zertifikate}

Edge holt pro Hostname ein Zertifikat bei Let’s Encrypt (ACME HTTP-01) und erneuert es, wenn weniger als 30 Tage übrig sind. Die Zertifikate liegen verschlüsselt in der Datenbank; Status und Ablauf stehen unter **Domains › DNS & Zertifikate**, Warnungen kommen über die Benachrichtigungen. Das ACME-Konto (E-Mail) und die Staging-CA stellst du unter Domains › Eingang › Ändern ein; `CON10ER_EDGE_ACME_DIRECTORY` legt das Verzeichnis fest (z. B. Pebble für Tests). Wildcard-Zertifikate per DNS-01: siehe [Wildcard-Zertifikate](hb:domains/wildcard-zertifikate).

## Schutz und Zugriffslog {#schutz}

Pro Route: Weiterleitung auf HTTPS, HSTS (Standard max-age 6 Monate), maximale Upload-Größe, IP-Freigaben, Rate-Limit (Standard 100 Anfragen pro Minute und IP, pro Route änderbar; statische Dateien zählen nicht, siehe [IP-Freigabe und Rate-Limit](hb:domains/routen-login#weitere)) und der [Routen-Login](hb:domains/routen-login). Edge hat **keine WAF**. Das Zugriffslog speichert Anfragen und TCP-Verbindungen; die Aufbewahrung stellst du ein (Standard 14 Tage).

## Fehlersuche {#fehlersuche}

| Meldung | Ursache und Abhilfe |
|---|---|
| „Hier läuft nichts“ | Der Name hat keine Route auf dieser Adresse. Soll dort die Oberfläche erscheinen, siehe [Unbekannte Namen](#unbekannte-namen). |
| Besucher mit gemeinsamer Adresse | IPv6-Besucher kommen mit der Adresse des Docker-Netzes an, siehe [IPv6](#ipv6). |
| Port belegt | Ein anderer Webserver oder Proxy hört schon auf 80/443. Stoppe ihn oder stelle die Edge-Ports um. |
| Keine Berechtigung für Ports unter 1024 | `CAP_NET_BIND_SERVICE` fehlt. |
| Die Adresse liegt an keinem Interface | Die IP des Mandanten ist am Betriebssystem noch nicht eingerichtet (Einstellungen › Server › Netzwerk). |
| Port 80 nicht erreichbar (Zertifikat) | Firewall oder Anbieter blockiert Port 80; Let’s Encrypt prüft über HTTP. |
| DNS zeigt nicht auf diesen Server | Der A/AAAA-Eintrag zeigt woanders hin; das Ziel nennt der Domain-Assistent. |
| 502 „Host nicht verbunden“ | Der Agent des Hosts ist getrennt; siehe Hosts. |
| Braucht Agent / Agent aktualisieren | Agent installieren bzw. aktualisieren. |
