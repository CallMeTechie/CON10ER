---
title: GateControl anbinden
summary: Der öffentliche Eingang ist GateControl (optional). Pro Host verbindet ein schlankes Gateway die Projektnetze; CON10ER legt die Routen in GateControl an und hält sie aktuell.
order: 10
related: [domains/tunnel, domains/zertifikate, domains/oberflaeche, domains/probleme]
open_in: /domains/proxy
open_in_label: GateControl
keywords: [gatecontrol, gateway, reverse proxy, domain, hostname, route, integrations-token, installation, lizenz, routen-login, ip-freigabe, hsts, umleitung, zugriffslog, tcp, konflikt]
updated: 0.3.0
questions: Wie mache ich einen Container unter einer Domain erreichbar? | Brauche ich GateControl? | Brauchen meine Container noch Ports auf dem Host? | Wie schütze ich eine Seite mit einem Login?
---

## Was GateControl macht {#was}

**GateControl** ist der öffentliche Eingang deiner Dienste. Es nimmt die Anfragen aus dem Internet an (HTTPS auf Port 443, TCP-Ports), holt die Zertifikate und leitet jede Domain über ein **Gateway** an den richtigen Container weiter.

GateControl ist **optional**. Ohne GateControl sind deine Dienste nur intern erreichbar: im Projektnetz oder über einen eigenen Reverse-Proxy (siehe [CON10ER hinter einem Reverse-Proxy](hb:betrieb/reverse-proxy)). Die Routen bleiben in CON10ER gespeichert. [In CON10ER öffnen: GateControl](app:/domains/proxy)

## Verbinden {#verbinden}

1. Lege in GateControl unter den API-Tokens ein Token mit dem Scope **integration** an.
2. Öffne in CON10ER **Domains → GateControl** und trage die **Server-URL** (zum Beispiel `https://gc.example.de`) und das Token ein.
3. CON10ER prüft den Server und die Version der Schnittstelle, meldet diese Installation an und speichert das Token verschlüsselt.

Eine CON10ER-Installation verbindet sich mit genau einem GateControl. Für die Anbindung braucht GateControl eine Edition mit API-Tokens, HTTP- und TCP-Routen.

## Gateway pro Host {#gateway}

Auf jedem Host, dessen Dienste öffentlich sein sollen, läuft ein kleiner Container `con10er-gateway`. Er erreicht die Dienste im Projektnetz per Docker-DNS, braucht **keinen** Docker-Socket und kein Host-Netz. Die Container brauchen keine Ports auf dem Host mehr. Wie GateControl das Gateway erreicht, legt der Modus fest:

- **Direkt:** für einen Server mit fester öffentlicher IP. GateControl verbindet sich per mTLS auf einen Port des Hosts (Standard 8443).
- **Tunnel:** für Heimserver ohne öffentliche IPv4, siehe [Gateway im Tunnel-Modus](hb:domains/tunnel).
- **Lokal:** wenn GateControl auf derselben Maschine läuft.

CON10ER schlägt den Modus anhand der IP-Adressen vor, koppelt das Gateway automatisch über das Integrations-Token und legt die Version des Gateways fest.

## Eine Domain anlegen {#domain}

1. Öffne **Domains** und klicke auf **+ Domain hinzufügen**. [In CON10ER öffnen: Domains](app:/domains)
2. Wähle den Host, trage den **Hostnamen** ein (optional einen **Pfad** wie `/api`) und wähle Projekt, Dienst und Port **im Container**.
3. Speichere. CON10ER gleicht die Route sofort mit GateControl ab.

Der DNS-Eintrag der Domain zeigt auf die öffentliche IP von **GateControl**, nicht auf die des Hosts. Gibt es den Hostnamen in GateControl schon als manuelle Route, übernimmt CON10ER ihn nicht und zeigt einen **Konflikt**.

## Nicht-HTTP-Dienste (TCP) {#tcp}

Für Dienste ohne HTTP (MQTT, SSH für Git, Spiele) legst du eine **TCP-Route** mit einem Eingangsport an. GateControl leitet die Verbindung unverändert weiter; TLS spricht der Dienst selbst. Ein Eingangsport gilt für alle Hosts zusammen und gehört genau einer Route. Die Ports 22, 80, 443 und 51820 gehören GateControl.

## Standards und Schutz pro Route {#schutz}

Unter **Standards für neue Routen** stellst du ein, was für jede Domain gilt: **HTTP auf HTTPS umleiten**, **HSTS** und eine **Upload-Grenze**. Pro Domain kannst du das überschreiben und zusätzlich eine **IP-Freigabe** setzen oder den **Routen-Login (GateControl)** einschalten. Die Anmeldemethode und weiteren Schutz (WAF, Geo, Rate-Limit) stellst du in GateControl ein; CON10ER zeigt ihn nur an.

## Zugriffslog {#log}

Das **Zugriffslog** kommt aus GateControl und zeigt nur die Routen dieser Installation: Uhrzeit, Status, Domain, Anfrage, Ziel und Dauer.
