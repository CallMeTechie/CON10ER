---
title: Wenn etwas nicht klappt
summary: Gateway offline, Konflikt in GateControl, Zertifikat kommt nicht, Grenzen von Let’s Encrypt: die häufigsten Probleme mit Domains und was hilft.
order: 40
related: [domains/proxy, domains/zertifikate]
open_in: /domains/proxy
open_in_label: GateControl
keywords: [fehler, gateway offline, konflikt, zertifikat fehlt, rate limit, too many certificates, 502, 404, 403, dns, firewall, mtls]
updated: 0.3.0
questions: Das Gateway ist offline – was tun? | Warum übernimmt GateControl meine Domain nicht? | Warum bekomme ich kein Zertifikat?
---

## Das Gateway ist offline {#gateway-offline}

GateControl hört keinen Herzschlag mehr vom Gateway eines Hosts. Prüfe, ob der Host verbunden ist und der Container `con10er-gateway` läuft. Im Modus **Direkt** muss der mTLS-Port (Standard 8443) für die IP von GateControl offen sein; im Modus **Tunnel** muss der Host GateControl per HTTPS und WireGuard erreichen. Mit **Jetzt abgleichen** richtet CON10ER das Gateway neu ein.

## Konflikt in GateControl {#konflikt}

Gibt es einen Hostnamen oder TCP-Port in GateControl schon (manuell oder durch eine andere Installation), übernimmt GateControl die Route nicht. CON10ER zeigt den Konflikt mit einem Link in GateControl. Entferne dort die alte Route oder wähle einen anderen Namen.

## Das Zertifikat kommt nicht {#zertifikat}

- **DNS zeigt nicht auf GateControl:** Prüfe mit `dig +short deine-domain`, ob die öffentliche IP von GateControl herauskommt.
- **Port 80 von GateControl nicht erreichbar:** HTTP-01 braucht ihn auf dem GateControl-Server.
- **Lizenzgrenze:** GateControl meldet `license_limit`, wenn Routen oder Gateways der Edition ausgeschöpft sind.

Hast du die Ursache behoben, klicke bei dem Zertifikat auf **Neu ausstellen**.

## Grenzen von Let’s Encrypt {#rate-limits}

Let’s Encrypt begrenzt, wie viele Zertifikate du anfordern darfst, zum Beispiel höchstens 5 gleiche Zertifikate pro Woche. Die Meldung enthält dann `too many certificates` oder `rateLimited`. Warte, bis die Grenze abgelaufen ist, und nutze zum Ausprobieren die Staging-Umgebung von GateControl.

## Die Seite zeigt 404, 403 oder 502 {#status-codes}

- **404:** Für diesen Hostnamen gibt es keine Route in GateControl. Prüfe den Abgleich der Route.
- **401 oder 403:** Routen-Login oder IP-Freigabe greifen.
- **502:** Das Gateway erreicht den Ziel-Container nicht, oder er spricht HTTPS: dann **Ziel spricht HTTPS** einschalten.
