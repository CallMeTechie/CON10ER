---
title: Eingang wählen
summary: Wo Anfragen aus dem Internet ankommen – GateControl, CON10ER Edge im Server oder kein öffentlicher Eingang. Routen, Vorschläge und Domains bleiben gleich.
order: 40
related: [domains/edge, domains/routen-login, gatecontrol/anbinden, mandanten/eigene-ip]
open_in: /domains/ingress
open_in_label: Domains › Eingang
keywords: [eingang, ingress, edge, con10er edge, gatecontrol, reverse-proxy, wechseln, 80, 443]
updated: 0.4.0
questions: Edge oder GateControl? | Kann ich den Eingang später wechseln? | Was passiert mit meinen Routen beim Wechsel?
---

Der **Eingang** ist der Ort, an dem Anfragen aus dem Internet ankommen. CON10ER kennt drei Wege, die du unter **Domains › Eingang** wählst:

| Eingang | Wann passt er? |
|---|---|
| **CON10ER Edge** | Alles soll auf dem CON10ER-Server ankommen. Edge ist in den Server eingebaut, braucht keinen zusätzlichen Container und keinen Proxy pro Host. Mandanten können eigene IP-Adressen bekommen. |
| **GateControl** | Du betreibst GateControl schon. Pro Host läuft ein Container-Gateway; Schutz wie WAF und Geo-Filter stellst du in GateControl ein. |
| **Keiner** | Keine öffentlichen Routen. Die Dienste sind nur intern erreichbar, oder du betreibst einen eigenen Reverse-Proxy. |

## Was gleich bleibt {#gleich}

Routen, Domain-Vorschläge, der Domain-Assistent und die Oberfläche sind bei allen Eingängen dieselben. Nur das Backend des Abgleichs wechselt: Mit GateControl legt CON10ER die Routen über dessen API an, mit Edge bedient der Server sie selbst. Die DNS-Ziele folgen dem Eingang: bei GateControl seine öffentliche IP, bei Edge die IP des Mandanten oder – ohne eigene IP – die des Servers.

## Wechseln {#wechseln}

Den Eingang wählen Plattform-Administratoren. Ein Wechsel ist jederzeit möglich:

1. **Domains › Eingang** öffnen und den neuen Eingang anklicken.
2. Die Rückfrage bestätigen. CON10ER nimmt die Routen beim alten Eingang heraus (bei GateControl werden die verwalteten Routen dort gelöscht, die Gateways bleiben stehen) und übergibt sie dem neuen.
3. Zertifikate werden neu geholt, beim Wechsel zu Edge per ACME HTTP-01 pro Hostname.
4. DNS-Einträge anpassen: Pflegt CON10ER die Zone selbst, geschieht das automatisch. Bei einem fremden Anbieter zeigt der Domain-Assistent die neuen Ziele.

Der Assistent kann den Wechsel als Plan vorbereiten (Werkzeug `ingress_set`); ausführen musst du ihn selbst freigeben.

## Edge oder GateControl? {#auswahl}

- **Edge**, wenn alles auf diesem Server ankommen soll, Mandanten eigene IPs brauchen oder du keinen zweiten Dienst betreiben willst.
- **GateControl**, wenn du ihn schon nutzt, Heimserver ohne feste IP per Tunnel anbinden willst oder seine WAF brauchst. CON10ER Edge hat keine WAF; dort schützen IP-Freigaben, Rate-Limit und Routen-Login.
