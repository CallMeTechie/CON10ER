---
title: CON10ER Edge
summary: Der eingebaute Eingang im CON10ER-Server – Ports und Firewall, eigene IPs der Mandanten, Weiterleitung über den Agenten, Zertifikate, Schutz und Fehlersuche.
order: 41
related: [domains/eingang, domains/routen-login, mandanten/eigene-ip, domains/routen]
open_in: /domains/ingress
open_in_label: Domains › Eingang
keywords: [edge, con10er edge, reverse-proxy, firewall, port 80, port 443, acme, lets encrypt, http-01, zertifikat, agent, proxy-stream, docker-tcp, hsts, rate-limit, zugriffslog, port belegt]
updated: 0.4.0
questions: Welche Ports muss ich freigeben? | Warum braucht mein Host den Agenten? | Warum bekommt meine Domain kein Zertifikat? | Was bedeutet „Port belegt“?
---

CON10ER Edge ist ein Reverse-Proxy im CON10ER-Server selbst. Er nimmt HTTP und HTTPS auf Port 80/443 sowie die TCP-Ports der Routen an und leitet sie an die Dienste der Projekte weiter. Es läuft kein zusätzlicher Container und kein Proxy pro Host.

## Ports und Firewall {#ports}

| Port | Zweck |
|---|---|
| 80/TCP | HTTP, Weiterleitung auf HTTPS und die Prüfung von Let’s Encrypt (HTTP-01) |
| 443/TCP | HTTPS mit einem Zertifikat pro Hostname |
| Eingangsports der TCP-Routen | z. B. 2222 für Git über SSH |

Gib diese Ports in der Firewall des Servers und beim Anbieter frei. Die Ports stellst du mit `CON10ER_EDGE_HTTP_ADDR` (Standard `:80`) und `CON10ER_EDGE_HTTPS_ADDR` (Standard `:443`) ein. Im Container (Benutzer 65532) erlaubt Docker Ports unter 1024 im Netz des Containers ohnehin (`net.ipv4.ip_unprivileged_port_start=0`); mit `install.sh --edge` lauscht Edge im Container auf 80/443 und der Server veröffentlicht seine Ports 80/443 dorthin, siehe [Installation](hb:erste-schritte/installation#edge). Läuft CON10ER als Programm ohne root, braucht der Prozess die Berechtigung für Ports unter 1024 (`CAP_NET_BIND_SERVICE`, z. B. `AmbientCapabilities=CAP_NET_BIND_SERVICE` in systemd).

Nutzt das eigene HTTPS von CON10ER dieselben Ports (mit `install.sh --edge` sind 443 und 80 vorbelegt), teilen sich beide die Ports: Edge beantwortet die Hostnamen seiner Routen, alle anderen Anfragen gehen an CON10ER selbst. Die Oberfläche kann zusätzlich eine Edge-Route sein (Ziel „CON10ER-Oberfläche“).

## IP-Adressen und Mandanten {#ips}

Edge hört auf der Adresse des Servers und auf jeder eigenen IP eines Mandanten (**Einstellungen › Server › Netzwerk**). Routen eines Mandanten mit eigener IP antworten **nur** auf dessen IP; Routen des Mandanten „Standard“ und von Mandanten ohne eigene IP antworten auf der Adresse des Servers. TCP-Ports gelten pro IP: Zwei Mandanten mit eigener IP können beide Port 2222 nutzen. Welche Server-Adressen Edge bindet, legst du bei Bedarf mit `CON10ER_EDGE_SERVER_IPS` fest.

Die Spalte **Port 80/443** unter Einstellungen › Server › Netzwerk zeigt, ob Edge auf der Adresse antwortet. Geprüft wird vom Server aus; ob die Adresse auch aus dem Internet erreichbar ist, hängt zusätzlich von der Firewall des Anbieters ab.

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
| Port belegt | Ein anderer Webserver oder Proxy hört schon auf 80/443. Stoppe ihn oder stelle die Edge-Ports um. |
| Keine Berechtigung für Ports unter 1024 | `CAP_NET_BIND_SERVICE` fehlt. |
| Die Adresse liegt an keinem Interface | Die IP des Mandanten ist am Betriebssystem noch nicht eingerichtet (Einstellungen › Server › Netzwerk). |
| Port 80 nicht erreichbar (Zertifikat) | Firewall oder Anbieter blockiert Port 80; Let’s Encrypt prüft über HTTP. |
| DNS zeigt nicht auf diesen Server | Der A/AAAA-Eintrag zeigt woanders hin; das Ziel nennt der Domain-Assistent. |
| 502 „Host nicht verbunden“ | Der Agent des Hosts ist getrennt; siehe Hosts. |
| Braucht Agent / Agent aktualisieren | Agent installieren bzw. aktualisieren. |
