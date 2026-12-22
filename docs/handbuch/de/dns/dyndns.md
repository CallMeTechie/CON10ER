---
title: DynDNS
summary: Wenn sich die öffentliche IP von GateControl ändern kann – CON10ER überwacht sie und zieht die Wildcard-Einträge über die API des Anbieters nach.
order: 60
related: [dns/wildcard, dns/probleme]
open_in: /domains/dns
open_in_label: Domains › DNS & Zertifikate
keywords: [dyndns, dynamische ip, heimserver, ip änderung, wildcard, api token]
updated: 0.3.0
---

Ein VPS hat meist eine feste IP. Zu Hause oder bei manchen Anbietern ändert sie sich aber, etwa nach einer Zwangstrennung. Dann zeigen deine DNS-Einträge ins Leere. **DynDNS** in CON10ER gleicht das aus.

## Wann brauche ich das? {#wann}

Nur wenn sich die öffentliche IP von **GateControl** ändern kann: Alle Einträge zeigen auf GateControl. Hosts im Heimnetz brauchen es nicht, sie nutzen das Gateway im Modus Tunnel. Ohne GateControl-Verbindung folgt DynDNS der IP dieses Servers (etwa hinter einem eigenen Reverse-Proxy). Mit fester IP lässt du es aus. DynDNS gibt es für den Wildcard-Weg mit einem Anbieter, der eine API hat (Cloudflare, Hetzner, INWX, IONOS, OVH, deSEC), und mit hinterlegtem Token.

## Einschalten {#einrichten}

Im Wildcard-Assistenten unter **DynDNS (optional)** oder in der Zonenkarte mit **DynDNS: IP-Änderungen nachziehen**. Du brauchst das Recht `dns:manage`.

## So funktioniert es {#funktionsweise}

Alle 5 Minuten fragt CON10ER GateControl nach seiner öffentlichen IPv4 und IPv6 (ohne GateControl: Cloudflare und Google nach der des Servers). Hat sich etwas geändert, setzt es die A- und AAAA-Einträge der Wildcard-Namen über die API neu. Jede Änderung steht im Audit-Log und geht als Ereignis `dns.dyndns.updated` an deine Benachrichtigungskanäle; scheitert die Änderung, siehst du den Fehler auch in der Zonenkarte.

> [!ACHTUNG]
> Hinter DS-Lite oder CGNAT hat dein Anschluss keine eigene öffentliche IPv4. Dann hilft DynDNS für IPv4 nicht; nimm für den Host das Gateway im Modus Tunnel.
