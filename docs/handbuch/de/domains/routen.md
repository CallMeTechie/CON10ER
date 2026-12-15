---
title: Domains von Hand anlegen
summary: Eine einzelne Domain, eine Pfad-Route oder eine TCP-Route anlegen, mit TLS durch GateControl, WAF und Routen-Login. Für ganze Projekte geht es schneller über „Domain zuweisen“.
order: 20
related: [domains/projekt, gatecontrol/anbinden, gatecontrol/zertifikate]
open_in: /domains
open_in_label: Domains
keywords: [domain, route, hostname, pfad, pfad-route, tcp, tcp-route, eingangsport, tls, tls durch gatecontrol, waf, routen-login, ip-freigabe, hsts, ziel spricht https, upload, konflikt, abgleich]
updated: 0.3.0
questions: Wie lege ich eine einzelne Domain an? | Wie mache ich einen Dienst ohne HTTP erreichbar? | Wie schütze ich eine Seite mit einem Login? | Was bedeutet „TLS durch GateControl“?
---

## Eine Domain anlegen {#domain}

1. Öffne **Domains** und klicke auf **+ Domain hinzufügen**. [In CON10ER öffnen: Domains](app:/domains)
2. Wähle den **Host**, auf dem der Dienst läuft, und die Art **HTTP**.
3. Trag den **Hostnamen** ein, zum Beispiel `wiki.example.de`. Optional gibst du einen **Pfad** an, etwa `/api`.
4. Wähle Projekt, Dienst und den Port **im Container**. Oder wähle als Ziel die **CON10ER-Oberfläche**.
5. Speichere. CON10ER gleicht die Route sofort mit GateControl ab.

Der DNS-Eintrag der Domain zeigt auf die öffentliche IP von **GateControl**, nicht auf die des Hosts. Hat der Host noch kein Gateway, bleibt die Route gespeichert und wird erst öffentlich, wenn du eines einrichtest (siehe [Gateway pro Host](hb:gatecontrol/gateway)).

Eine **Pfad-Route** (`shop.example.de/api`) braucht eine Route ohne Pfad für denselben Hostnamen auf demselben Host. GateControl wählt den längsten passenden Pfad. Normalerweise bekommt der Dienst den Pfad unverändert (`/api/kunden`). Erwartet er die Anfragen ohne Präfix, schalte **Präfix vor der Weiterleitung entfernen** ein: Dann kommt `/api/kunden` als `/kunden` an.

## Dienste ohne HTTP (TCP) {#tcp}

Für Dienste ohne HTTP, etwa MQTT, SSH für Git oder Spieleserver, legst du eine **TCP-Route** mit einem **Eingangsport** an. Ein Eingangsport gilt für alle Hosts zusammen und gehört genau einer Route. Die Ports 22, 80, 443 und 51820 gehören GateControl.

Bei **TLS** hast du zwei Möglichkeiten:

- **Ohne TLS** leitet GateControl die Verbindung unverändert weiter. Spricht der Dienst selbst TLS (zum Beispiel MQTT auf 8883 mit eigenem Zertifikat), ist das richtig.
- **TLS durch GateControl** beendet die Verschlüsselung bei GateControl, mit einem eigenen Zertifikat für den Hostnamen, und leitet Klartext an den Dienst. Dann braucht der Dienst kein Zertifikat. Das gibt es erst ab Vertrag V0.2 von GateControl.

## Schutz pro Route {#schutz}

Im Routen-Dialog siehst du unter **Schutz**:

- **Routen-Login (GateControl):** Vor der Seite steht eine Anmeldung von GateControl. Die Anmeldemethode (Passwort, E-Mail-Code oder TOTP) stellst du in GateControl ein.
- **WAF (GateControl):** Die Web Application Firewall filtert Angriffe. Das geht nur, wenn deine Edition die WAF enthält.
- **IP-Freigabe:** Nur diese Adressen oder Netze dürfen zugreifen, zum Beispiel `198.51.100.0/24`.

Weiteren Schutz wie Geo-Filter, Rate-Limit oder Bot-Blocker stellst du in GateControl ein. Der Link **Schutz in GateControl einstellen** führt direkt zur Route. Was dort aktiv ist, zeigt CON10ER im Dialog an.

Die Standards für neue Routen (HTTPS-Umleitung, HSTS, WAF) legst du auf dem Tab **GateControl** fest (siehe [GateControl anbinden](hb:gatecontrol/anbinden#standards)).

## Abgleich und Konflikte {#abgleich}

Oben im Routen-Dialog steht, ob GateControl die Route übernommen hat. In der Übersicht zeigt die Spalte **Herkunft und Hinweis** „verwaltet von CON10ER“ für übernommene Routen. Gibt es den Hostnamen oder Port in GateControl schon, siehst du einen **Konflikt** (siehe [Probleme und Konflikte](hb:gatecontrol/probleme#konflikt)).
