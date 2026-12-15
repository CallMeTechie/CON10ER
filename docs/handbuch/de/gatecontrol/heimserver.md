---
title: Heimserver ohne feste IP: Tunnel-Modus
summary: Heimserver hinter DS-Lite oder CGNAT sind von außen nicht erreichbar. Im Modus Tunnel baut das Gateway selbst einen WireGuard-Tunnel zu GateControl auf, ganz ohne Portfreigabe im Router.
order: 30
related: [gatecontrol/gateway, gatecontrol/anbinden, gatecontrol/probleme]
open_in: /domains/gatecontrol/gateway
open_in_label: Gateway einrichten
keywords: [tunnel, wireguard, gateway, ds-lite, cgnat, carrier-grade nat, ipv4, ipv6, heimserver, heimnetz, nas, raspberry pi, portfreigabe, router, fritzbox, dynamische ip, dyndns]
updated: 0.3.0
questions: Mein Anschluss hat DS-Lite – wie mache ich meine Domains erreichbar? | Wie finde ich heraus, ob ich eine öffentliche IPv4 habe? | Brauche ich eine Portfreigabe im Router? | Brauche ich DynDNS für meinen Heimserver?
---

## Worum es geht {#worum}

Viele Anschlüsse zu Hause haben keine eigene öffentliche IPv4 mehr (**DS-Lite**, **CGNAT**). Anfragen aus dem Internet kommen dann nie bei deinem Router an. Eine Portfreigabe hilft nicht, und eine wechselnde IP macht es noch schwerer.

Im Modus **Tunnel** dreht das Gateway die Richtung um: Es baut selbst eine verschlüsselte WireGuard-Verbindung **zu** GateControl auf. GateControl schickt die Anfragen durch diesen Tunnel zurück. Du brauchst keinen eingehenden Port, keine Portfreigabe und kein DynDNS für den Heimserver. [In CON10ER öffnen: Gateway einrichten](app:/domains/gatecontrol/gateway)

GateControl selbst läuft dabei auf einem Server mit fester öffentlicher IP, zum Beispiel einem kleinen VPS.

## Einrichten {#einrichten}

1. Verbinde CON10ER mit GateControl (siehe [GateControl anbinden](hb:gatecontrol/anbinden)).
2. Klicke unter **Domains › GateControl** auf **+ Gateway einrichten** und wähle den Heimserver.
3. CON10ER schlägt **Tunnel** vor, wenn es für den Host keine öffentliche IPv4 kennt. Übernimm den Vorschlag.
4. CON10ER legt das Gateway in GateControl an, koppelt es und startet den Container. Der Container darf nur ein Netzwerk-Interface für WireGuard anlegen; einen eingehenden Port braucht er nicht.

Die DNS-Einträge deiner Domains zeigen wie immer auf die öffentliche IP von **GateControl**. Die Zertifikate holt GateControl; der Heimserver braucht keines.

## Ob du eine öffentliche IPv4 hast {#ipv4}

Vergleiche die WAN-Adresse in deinem Router mit der Adresse, die eine Seite wie `ifconfig.me` anzeigt:

- Sind beide **gleich**, hast du eine öffentliche IPv4. Dann geht auch **Direkt**, wenn du im Router den Port des Gateways (Standard 8443) an den Server weiterleitest.
- Sind sie **verschieden**, oder beginnt die Router-Adresse mit `100.64.` bis `100.127.`, hast du keine eigene öffentliche IPv4. Nimm **Tunnel**.

Im Zweifel nimm **Tunnel**. Das funktioniert an jedem Anschluss.

## Was der Router braucht {#router}

Nichts Eingehendes. Der Heimserver muss nur nach außen dürfen:

- HTTPS (TCP 443) zu GateControl, für Einstellungen und Herzschlag;
- WireGuard zum WireGuard-Port von GateControl (meist UDP 51820).

Das ist bei fast jedem Router so eingestellt.

## Was du beachten solltest {#hinweise}

- Jede Anfrage geht zweimal über deine Leitung (rein und raus). Für große Downloads ist der Upload deines Anschlusses die Grenze.
- Fällt deine Internetverbindung aus, steht das Gateway in CON10ER auf **offline**. Sobald die Leitung wieder da ist, baut es den Tunnel von selbst neu auf.
- UDP-Routen gehen nur im Modus Tunnel.
