---
title: GateControl anbinden
summary: GateControl ist der öffentliche Eingang deiner Dienste, und er ist optional. Du brauchst eine passende Edition und ein Integrations-Token; dann legt CON10ER die Routen selbst in GateControl an und hält sie aktuell.
order: 10
related: [gatecontrol/gateway, gatecontrol/zertifikate, gatecontrol/probleme, domains/routen]
open_in: /domains/gatecontrol
open_in_label: GateControl
keywords: [gatecontrol, anbinden, verbinden, integrations-token, token, api-token, con10er-integration, scope integration, lizenz, edition, pro, installation, trennen, aufräumen, reverse proxy, öffentlich, zugriffslog, standards, hsts, umleitung, waf]
updated: 0.3.0
questions: Brauche ich GateControl? | Wie verbinde ich CON10ER mit GateControl? | Welche Lizenz braucht GateControl dafür? | Wie lege ich das Integrations-Token an? | Was passiert beim Trennen?
---

## Was GateControl macht {#was}

**GateControl** ist der öffentliche Eingang deiner Dienste. Es nimmt die Anfragen aus dem Internet an (HTTPS auf Port 443 und TCP-Ports), holt die Zertifikate und schickt jede Anfrage über ein **Gateway** an den richtigen Container.

So sieht der Weg einer Anfrage aus:

1. Der Browser fragt `shop.example.de` an. Der DNS-Eintrag zeigt auf die öffentliche IP von **GateControl**.
2. GateControl beendet HTTPS mit seinem Zertifikat für diesen Hostnamen.
3. GateControl reicht die Anfrage an das **Gateway** des Hosts weiter, auf dem der Stack läuft.
4. Das Gateway findet den Container im Projektnetz und gibt ihm die Anfrage.

Du verwaltest das alles in CON10ER. In GateControl stellst du nur den Schutz ein, zum Beispiel die Anmeldemethode des Routen-Logins.

## Ohne GateControl {#ohne}

GateControl ist **optional**. Ohne GateControl sind deine Dienste nur intern erreichbar: im Projektnetz, über veröffentlichte Ports oder über einen eigenen Reverse-Proxy (siehe [CON10ER hinter einem Reverse-Proxy](hb:betrieb/reverse-proxy)). Domains, die du in CON10ER anlegst, bleiben gespeichert. Sobald du GateControl verbindest, legt CON10ER die Routen an. [In CON10ER öffnen: GateControl](app:/domains/gatecontrol)

## Voraussetzungen {#voraussetzungen}

- Ein **GateControl-Server** mit fester öffentlicher IP, erreichbar über HTTPS, zum Beispiel `https://gc.example.de`.
- Eine **Edition** von GateControl mit API-Tokens, HTTP-Routen und TCP-Routen (siehe [Lizenz](#lizenz)).
- In CON10ER das Recht **proxy:manage** für die ganze Installation. Zum Ansehen reicht **proxy:read**.
- Für jeden Host, dessen Dienste öffentlich sein sollen, später ein Gateway (siehe [Gateway pro Host](hb:gatecontrol/gateway)).

Eine CON10ER-Installation verbindet sich mit genau **einem** GateControl. Ein GateControl kann dagegen mehrere CON10ER-Installationen bedienen; jede sieht nur ihre eigenen Routen und Gateways.

## Lizenz in GateControl {#lizenz}

CON10ER nutzt die Lizenzwerte, die GateControl ohnehin hat. Die Karte **Lizenz in GateControl** zeigt sie an:

| Wert | Wofür |
|---|---|
| API-Tokens | ohne sie gibt es kein Integrations-Token |
| HTTP-Routen | jede Domain und jede Pfad-Route |
| TCP-Routen | Dienste ohne HTTP, etwa MQTT oder SSH |
| Container-Gateways | jedes Gateway zählt als Gateway in GateControl |
| Routen-Login, WAF | nur, wenn du sie nutzt |

Ist ein Wert ausgeschöpft, legt GateControl neue Routen nicht an. CON10ER zeigt dann den Hinweis `license_limit` an der Route.

## Integrations-Token anlegen {#token}

1. Melde dich in GateControl als Administrator an.
2. Öffne **API-Tokens** und lege ein neues Token an.
3. Wähle als Recht **CON10ER-Integration** (Scope `integration`). Ein Token mit vollem Zugriff geht auch, ist aber nur für Tests gedacht.
4. Kopiere das Token. Es beginnt mit `gc_` und wird nur einmal angezeigt.

Das Token bindet sich bei der ersten Verbindung an **diese** CON10ER-Installation. Eine andere Installation kann es danach nicht mehr verwenden. Für eine zweite Installation legst du ein zweites Token an.

## Verbinden {#verbinden}

1. Öffne **Domains › GateControl**. [In CON10ER öffnen: GateControl](app:/domains/gatecontrol)
2. Trag die **Server-URL** ein, zum Beispiel `https://gc.example.de`, und füge das **Integrations-Token** ein.
3. Optional: Gib der Installation einen Namen. Ohne Namen nimmt CON10ER den Hostnamen der öffentlichen URL.
4. Klicke auf **Verbindung testen**. CON10ER prüft Erreichbarkeit, Version und Lizenz, ohne etwas zu speichern.
5. Klicke auf **Verbinden**. CON10ER meldet die Installation an und speichert das Token verschlüsselt. Es wird nie wieder angezeigt.

Danach zeigt die Verbindungskarte die öffentliche IP von GateControl, die Version, den letzten Abgleich und den Kurznamen dieser Installation (zum Beispiel `c10-7f3a`). Unter dieser Kennung findest du die Routen auch in GateControl.

Das Token tauschst du mit **Ersetzen** aus, etwa wenn du es in GateControl erneuert hast.

## Abgleich {#abgleich}

CON10ER gleicht die Routen sofort ab, wenn du eine Domain anlegst oder änderst, und zusätzlich jede Minute. Mit **Jetzt abgleichen** stößt du einen Abgleich von Hand an.

Routen, die CON10ER anlegt, gehören CON10ER. In GateControl sind bei ihnen **Ziel, Domain, Ports und Ein/Aus gesperrt**. So kann dort niemand aus Versehen etwas ändern, das CON10ER beim nächsten Abgleich wieder überschreibt. Den **Schutz** (Routen-Login, WAF, Geo-Filter, Rate-Limit) stellst du dagegen in GateControl ein; CON10ER zeigt ihn nur an.

Gibt es einen Hostnamen oder TCP-Port in GateControl schon, legt CON10ER die Route nicht an. Das heißt **Konflikt** (siehe [Probleme und Konflikte](hb:gatecontrol/probleme#konflikt)).

## Standards für neue Routen {#standards}

Auf dem Tab **GateControl** legst du fest, was für neue Routen gilt:

- **HTTP auf HTTPS umleiten:** Wer `http://` aufruft, landet auf `https://`.
- **HSTS:** Browser merken sich, dass die Seite nur über HTTPS geht.
- **WAF für öffentliche Routen:** Die Web Application Firewall von GateControl filtert Angriffe. Das geht nur, wenn deine Edition die WAF enthält; sonst steht dort „Funktion von GateControl Pro“.

Pro Route kannst du das im Routen-Dialog ändern (siehe [Domains von Hand](hb:domains/routen#schutz)).

## Zugriffslog {#log}

Unten auf dem Tab steht das **Zugriffslog aus GateControl**. Es zeigt nur Anfragen an Routen dieser Installation: Uhrzeit, Status, Hostname und Ziel. Ein `401` kommt meist vom Routen-Login, ein `502` von einem Gateway, das offline ist, oder von einem Container, der nicht läuft.

## Trennen {#trennen}

Mit **Trennen** löst du die Verbindung. CON10ER fragt vorher nach:

- Mit **Aufräumen** (Standard) entfernt CON10ER zuerst seine Routen und Gateways in GateControl und die Gateway-Container auf den Hosts.
- Ohne Aufräumen bleibt in GateControl alles stehen, bis du es dort selbst löschst.

In beiden Fällen bleiben deine Domains in CON10ER gespeichert, und das Token wird gelöscht. Danach sind deine Dienste nur noch intern erreichbar. Verbindest du später wieder, auch mit einem neuen Token, legt CON10ER alles erneut an.
