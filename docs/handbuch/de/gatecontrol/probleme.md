---
title: Probleme und Konflikte
summary: Gateway offline, Konflikt mit einer manuellen Route, Lizenz ausgeschöpft, Zertifikat kommt nicht, Fehlerseiten 404, 401 oder 502: die häufigsten Probleme mit GateControl und was hilft.
order: 50
related: [gatecontrol/anbinden, gatecontrol/gateway, gatecontrol/zertifikate]
open_in: /domains/gatecontrol
open_in_label: GateControl
keywords: [fehler, problem, gateway offline, konflikt, manuelle route, port belegt, conflict_domain, conflict_port, license_limit, lizenz, zertifikat fehlt, rate limit, too many certificates, 502, 404, 401, 403, dns, firewall, mtls, abgleich, nicht übernommen]
updated: 0.3.0
questions: Das Gateway ist offline – was tun? | Warum übernimmt GateControl meine Domain nicht? | Was bedeutet Konflikt? | Warum bekomme ich kein Zertifikat? | Warum sehe ich 502 Bad Gateway?
---

## Das Gateway ist offline {#gateway-offline}

GateControl hört keinen Herzschlag mehr vom Gateway eines Hosts. In der Übersicht steht bei den Domains dieses Hosts „Gateway offline seit … · Route nicht erreichbar“. Prüfe der Reihe nach:

1. Ist der **Host** in CON10ER verbunden, und läuft der Container `con10er-gateway`?
2. Erreicht der Host GateControl per **HTTPS**?
3. Im Modus **Direkt:** Ist der Port (Standard 8443) in der Firewall für die IP von GateControl offen, auch in der Firewall deines Hosters?
4. Im Modus **Tunnel:** Darf der Host nach außen zum WireGuard-Port von GateControl?

Unter **Details** startest du einen **Verbindungstest**. Mit **Jetzt abgleichen** richtet CON10ER das Gateway neu ein. [In CON10ER öffnen: GateControl](app:/domains/gatecontrol)

## Konflikt mit einer manuellen Route {#konflikt}

Gibt es einen Hostnamen oder einen TCP-Port in GateControl schon, legt CON10ER die Route **nicht** an und überschreibt nichts. Das passiert, wenn du die Route vorher in GateControl von Hand angelegt hast oder wenn eine andere CON10ER-Installation sie nutzt.

Du siehst den Konflikt an drei Stellen:

- in der Übersicht als gelbe Zeile „Konflikt: manuelle Route in GateControl, nicht übernommen“,
- auf dem Tab **GateControl** unter **Herkunft der Routen**,
- in der Zusammenfassung von **Domain zuweisen**.

So löst du ihn:

- **In GateControl ansehen**, die alte Route dort löschen und dann **Jetzt abgleichen**, oder
- **Anderen Namen wählen** (bei TCP: anderen Port) für die Route in CON10ER.

## Lizenz ausgeschöpft {#lizenz}

Hat deine Edition keine freien HTTP-Routen, TCP-Routen oder Gateways mehr, lehnt GateControl neue an. Die Route zeigt dann `license_limit`. Die Karte **Lizenz in GateControl** zeigt, welcher Wert voll ist. Entferne nicht mehr gebrauchte Routen oder erweitere die Edition.

Fehlt die WAF in deiner Edition, legt GateControl die Route trotzdem an, nur ohne WAF.

## Das Zertifikat kommt nicht {#zertifikat}

- **DNS zeigt nicht auf GateControl:** Prüfe mit `dig +short deine-domain`, ob die öffentliche IP von GateControl herauskommt. Ein alter AAAA-Eintrag auf einen anderen Server ist ein häufiger Grund.
- **Port 80 bei GateControl nicht erreichbar:** HTTP-01 braucht ihn auf dem GateControl-Server, nicht auf deinem Host.
- **Domain-Prüfung von GateControl:** GateControl legt eine Route nur an, wenn der Hostname auf GateControl zeigt (oder ein Prüfeintrag `_gatecontrol-challenge` gesetzt ist). Ist CON10ER selbst der DNS-Server der Zone, beantwortet es diesen Eintrag automatisch.

Hast du die Ursache behoben, klicke bei der Route auf **Erneut versuchen** (siehe [Zertifikate](hb:gatecontrol/zertifikate#erneuern)).

## Grenzen von Let’s Encrypt {#rate-limits}

Let’s Encrypt begrenzt, wie viele Zertifikate du anfordern darfst, zum Beispiel höchstens 5 gleiche Zertifikate pro Woche. Die Meldung enthält dann `too many certificates` oder `rateLimited`. Warte, bis die Grenze abgelaufen ist. Zum Ausprobieren stellst du GateControl auf die Staging-Umgebung.

## Die Seite zeigt 404, 401 oder 502 {#status-codes}

- **404:** Für diesen Hostnamen gibt es keine Route in GateControl. Steht die Route unter **Domains**? Ist sie abgeglichen oder hat sie einen Konflikt?
- **401 oder 403:** Der **Routen-Login** oder eine **IP-Freigabe** greift. Das ist gewollt, wenn du sie eingeschaltet hast.
- **502:** Das Gateway erreicht den Container nicht, oder das Gateway ist offline. Läuft der Container? Stimmt der Port? Spricht der Dienst HTTPS statt HTTP, schalte **Ziel spricht HTTPS** ein.

## Die Route wird nicht abgeglichen {#abgleich}

Steht an einer Route „Nicht in GateControl“, fehlt meist eine Voraussetzung: Es gibt keine Verbindung zu GateControl, der Host hat noch **kein Gateway**, oder der Route fehlt etwas (eine Pfad-Route braucht eine Route ohne Pfad für denselben Hostnamen). Die Meldung an der Route sagt, was fehlt.
