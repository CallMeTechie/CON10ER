---
title: Heimserver ohne feste IP: Gateway im Tunnel-Modus
summary: Heimserver hinter DS-Lite oder CGNAT sind von außen nicht erreichbar. Im Modus Tunnel baut das Gateway selbst einen WireGuard-Tunnel zu GateControl auf – ohne Portfreigabe.
order: 35
related: [domains/proxy, domains/zertifikate, domains/probleme]
open_in: /domains/proxy
open_in_label: GateControl
keywords: [tunnel, wireguard, gateway, ds-lite, cgnat, carrier-grade nat, ipv4, ipv6, heimserver, nas, raspberry pi, portfreigabe, router, fritzbox]
updated: 0.3.0
questions: Mein Anschluss hat DS-Lite – wie mache ich meine Domains erreichbar? | Wie finde ich heraus, ob ich eine öffentliche IPv4 habe? | Brauche ich eine Portfreigabe im Router?
---

## Worum es geht {#worum}

Viele Anschlüsse zu Hause haben keine eigene öffentliche IPv4 mehr (**DS-Lite**, **CGNAT**). Anfragen aus dem Internet kommen dann nie bei deinem Router an, eine Portfreigabe hilft nicht.

Im Modus **Tunnel** dreht das Gateway die Richtung um: Es baut selbst eine verschlüsselte WireGuard-Verbindung **zu** GateControl auf. GateControl schickt die Anfragen durch diesen Tunnel zurück. Du brauchst keinen eingehenden Port und keine Portfreigabe. [In CON10ER öffnen: GateControl](app:/domains/proxy)

## Einrichten {#einrichten}

1. Verbinde CON10ER mit GateControl (siehe [GateControl anbinden](hb:domains/proxy)).
2. Klicke unter **Domains → GateControl** auf **Gateway einrichten** und wähle den Host.
3. CON10ER schlägt **Tunnel** vor, wenn der Host keine öffentliche IPv4 hat. Bestätige den Vorschlag.
4. CON10ER legt das Gateway in GateControl an, koppelt es und startet den Container. Er braucht nur das Recht, ein Netzwerk-Interface anzulegen; einen eingehenden Port braucht er nicht.

DNS-Einträge deiner Domains zeigen wie immer auf die öffentliche IP von GateControl. Zertifikate holt GateControl; der Heimserver braucht keines.

## Ob du eine öffentliche IPv4 hast {#ipv4}

Vergleiche die WAN-Adresse im Router mit der Adresse, die eine Seite wie `ifconfig.me` anzeigt. Sind sie verschieden oder beginnt die Router-Adresse mit `100.64.` bis `100.127.`, hast du keine eigene öffentliche IPv4: Nimm den Modus Tunnel.
