---
title: Externer Scan
summary: Prüft deine Domains von außen – TLS, Zertifikat, offene Ports, Sicherheits-Header, Umleitung auf HTTPS – und gibt eine Note von A+ bis F.
order: 66
runtimes: [docker, podman, swarm, kubernetes]
related: [schwachstellen/scanner-module, domains/routen, schwachstellen/kubernetes-pruefung]
open_in: /scans?tab=external
open_in_label: Schwachstellen › Extern
keywords: [externer scan, tls, ssl, zertifikat, ablauf, hsts, csp, x-frame-options, referrer-policy, permissions-policy, offene ports, docker-api 2375, note, a+, prüfdienst, txt-eintrag, _con10er-verify, scan_external, cnse]
updated: 0.10.0
questions: Wie sieht meine Domain von außen aus? | Warum hat meine Domain die Note C? | Welche Domains darf CON10ER prüfen? | Wie bestätige ich eine Domain per DNS? | Wann warnt CON10ER vor einem ablaufenden Zertifikat?
---

Der **Externe Scan** ist ein [Scanner-Modul](hb:schwachstellen/scanner-module). Er prüft, wie deine Domains **aus dem Internet** aussehen, und gibt jeder eine **Note von A+ bis F**.

## Was er prüft {#pruefungen}

- **TLS:** welche Versionen der Server annimmt (TLS 1.0 bis 1.3), schwache Cipher-Suites (ohne Forward Secrecy, CBC mit SHA-1, 3DES, RC4), OCSP-Stapling.
- **Zertifikat:** Aussteller, Kette (vertrauenswürdig, vollständig), passt der Name, Ablaufdatum, Schlüssellänge.
- **Ports:** 21, 22, 23, 25, 80, 443, 2375, 2376, 3306, 5432, 6379, 8080, 8443, 9090, 9100, 27017 (TCP). **Kritisch** sind die Docker-API (2375/2376), Datenbanken (MySQL, PostgreSQL, Redis, MongoDB) und Metriken (Prometheus 9090, node-exporter 9100).
- **HTTP:** Umleitung von HTTP auf HTTPS und die Sicherheits-Header `Strict-Transport-Security` (mind. 180 Tage), `Content-Security-Policy`, `X-Content-Type-Options`, `X-Frame-Options` (oder `frame-ancestors` in der CSP), `Referrer-Policy`, `Permissions-Policy`.
- **Banner:** ob der Server Software und Version nennt (`Server: nginx/1.18.0`, `X-Powered-By`).

## Die Note {#note}

Die schlechteste zutreffende Stufe bestimmt die Note; „Begründung der Note“ listet jede.

| Note | wenn |
|---|---|
| **F** | HTTPS nicht erreichbar, Zertifikat abgelaufen, gilt nicht für die Domain oder ist nicht vertrauenswürdig, Docker-API ohne TLS (2375) offen |
| **D** | nur TLS 1.0/1.1, Docker-API mit TLS (2376) offen |
| **C** | TLS 1.0 oder 1.1 noch aktiv, Datenbank- oder Metrik-Port offen, RSA-Schlüssel unter 2048 Bit |
| **B** | schwache Cipher-Suites, keine Umleitung auf HTTPS, Zertifikat läuft in weniger als 14 Tagen ab, FTP oder Telnet offen, drei oder mehr Sicherheits-Header fehlen |
| **A** | nichts davon |
| **A+** | A, alle sechs Header gesetzt und kein offener Port zum Prüfen (z. B. SSH für alle) |

## Welche Domains {#domains}

Geprüft werden nur **eigene** Domains – fremde Ziele nie:

- Domains, die CON10ER **verwaltet**: Proxy-Hosts und Domains von Stacks des Mandanten. Sie stehen von selbst in der Liste.
- Andere Domains nach einer **DNS-Bestätigung**: „Weitere Domain prüfen“ nennt einen TXT-Eintrag `_con10er-verify.<domain>` mit dem Wert `con10er-verify=<Token>`. Das Token gehört zu dieser Installation. Ein Eintrag auf einer übergeordneten Domain (`_con10er-verify.example.de`) bestätigt auch ihre Subdomains. Danach **Bestätigen**.

## Woher geprüft wird {#woher}

Eine selbst gehostete Installation kann sich nicht „von außen“ sehen. Darum prüft standardmäßig der **CON10ER-Prüfdienst** im Internet (con10er.com, Frankfurt): CON10ER schickt die Domains mit dem Lizenzschlüssel und bekommt den Bericht zurück. Der Dienst prüft nur die Domains, die CON10ER schickt, und nimmt nur Lizenzen mit diesem Modul an. Adresse: `CON10ER_EXTERNAL_SCAN_URL` (siehe [Konfiguration](hb:betrieb/konfiguration)).

Für Netze ohne Internet oder zum Testen stellt der Betreiber unter [Einstellungen › Server › Scanner-Module](app:/settings/server/scan-modules) **„Von diesem Server aus (nicht von außen)“** ein. Dann prüft der CON10ER-Server selbst mit denselben Regeln – Firewalls und NAT sehen von außen aber anders aus. Der Bericht sagt jeweils, woher geprüft wurde.

## Wann er läuft {#wann}

- **Erneut prüfen** im Bericht einer Domain, oder „Jetzt scannen › Externer Scan“.
- **Wöchentlich prüfen** je Domain: CON10ER prüft die Domain, wenn die letzte Prüfung eine Woche alt ist.
- Jede **Domain-Prüfung** zählt als **ein Scan** des Kontingents.

**Benachrichtigungen:** Läuft ein Zertifikat in weniger als 14 Tagen ab oder ist es abgelaufen, kommt eine Nachricht (`scan.external.certificate`); wird die Note schlechter, ebenfalls (`scan.external.grade`) – jeweils einmal je Änderung.

## Der Assistent {#assistent}

`get_external_scan` liest Domains, Noten und Berichte, `scan_external` startet Prüfungen als Plan mit Preis. Domains anlegen, bestätigen und die wöchentliche Prüfung schalten bleibt bei einem Menschen.

## Grenzen {#grenzen}

- Geprüft wird die erste Adresse der Domain (A/AAAA); Lastverteiler mit verschiedenen Servern können verschieden antworten.
- SSLv3 und SSLv2 werden nicht mehr geprüft; Server, die nur diese anbieten, gelten als „HTTPS nicht erreichbar“.
- Die Port-Prüfung ist ein Verbindungsaufbau, keine Erkennung des Dienstes; Ports außerhalb der Liste bleiben außen vor.
