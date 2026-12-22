---
title: Den Weg wählen
summary: Wildcard beim eigenen DNS-Anbieter oder CON10ER als DNS-Server – Vor- und Nachteile beider Wege und welcher zu deinem Server passt.
order: 20
related: [dns/delegation, dns/wildcard, dns/dns-server]
open_in: /domains/dns
open_in_label: Domains › DNS & Zertifikate
keywords: [dns, wildcard, weg, vergleich, nameserver, empfehlung, anbieter, port 53]
updated: 0.3.0
---

Damit deine Projekte unter eigenen Namen erreichbar sind, müssen diese Namen auf GateControl zeigen, den öffentlichen Eingang. CON10ER bietet dafür zwei Wege. Beide liefern dieselben Zertifikate von Let’s Encrypt, und du kannst pro Zone anders entscheiden und später wechseln. [In CON10ER öffnen: DNS einrichten](app:/domains/dns/new)

## Ziel ist die IP von GateControl {#ziel}

Egal welchen Weg du nimmst: Alle DNS-Einträge deiner Domains zeigen auf die öffentliche IP von **GateControl**, nicht auf den Host, auf dem ein Projekt läuft. GateControl nimmt die Anfragen an und reicht sie über das Gateway des Hosts weiter. Deshalb ist es auch egal, ob ein Host eine feste IP hat oder zu Hause hinter DS-Lite steht.

Die IP von GateControl siehst du unter **Domains › GateControl** und in jeder Prüfung als **Ziel GateControl**. Ohne Verbindung zu GateControl gibt es keinen öffentlichen Eingang (siehe [GateControl anbinden](hb:gatecontrol/anbinden#ohne)).

## Die beiden Wege im Vergleich {#vergleich}

| | Wildcard beim Anbieter | CON10ER als DNS-Server |
|---|---|---|
| Wer pflegt die Einträge? | dein Anbieter, einmalig `*.example.de` | CON10ER, automatisch pro Projekt |
| Port 53 nötig? | nein | ja, UDP und TCP von außen |
| API-Token nötig? | für Setzen per API und DynDNS | nein |
| Ausfallsicherheit | beim Anbieter | eigener zweiter Nameserver empfohlen |
| Namen außerhalb der Wildcard | trägst du selbst ein | legt CON10ER an |

## Wildcard beim Anbieter {#wildcard}

Deine Domain bleibt, wo sie ist. Du trägst einmal einen **Wildcard-Eintrag** wie `*.example.de` ein, der auf GateControl zeigt. Danach antwortet jeder Name unter `example.de`, der nicht ausdrücklich anders eingetragen ist, mit der IP von GateControl. CON10ER prüft live, ob der Eintrag ankommt, und setzt ihn auf Wunsch über die API deines Anbieters.

Gut geeignet, wenn deine Domain schon bei Cloudflare, Hetzner, INWX, IONOS, OVH oder deSEC liegt, wenn Port 53 nicht frei ist oder dein Server hinter NAT steht. Details: [Wildcard beim Anbieter](hb:dns/wildcard).

## CON10ER als DNS-Server {#dns-server}

Du gibst eine Subdomain wie `apps.example.de` per NS-Eintrag an CON10ER ab. CON10ER beantwortet sie mit seinem eingebauten DNS-Server: Jedes Projekt bekommt automatisch seinen Eintrag, und du siehst alle Einträge an einer Stelle.

Voraussetzung ist eine öffentliche IP, unter der Port 53 (UDP und TCP) von außen erreichbar ist. Details: [CON10ER als DNS-Server](hb:dns/dns-server).

## Was empfiehlt CON10ER? {#empfehlung}

Der Assistent schaut auf deinen Server: Hat er eine feste öffentliche IP, die direkt auf ihm liegt, empfiehlt er CON10ER als DNS-Server für eine Subdomain – das spart später die meiste Arbeit. Steht der Server hinter NAT oder in einem Container-Netz, weist er darauf hin, dass Port 53 weitergeleitet werden muss; der Wildcard-Weg kommt ohne aus. Ohne öffentliche IPv4 (DS-Lite, CGNAT) bleibt nur der Wildcard-Weg; die Einträge zeigen auf GateControl, der Host nutzt das Gateway im Modus Tunnel.

## Später wechseln {#wechseln}

In **Domains › DNS & Zertifikate** wählst du pro Zone den anderen Weg. CON10ER fragt vorher nach. Prüfe nach dem Wechsel die Einträge beim Anbieter: Beim Wechsel zum DNS-Server brauchst du die Delegation, beim Wechsel zur Wildcard die Wildcard-Einträge – und die alte Delegation solltest du entfernen.
