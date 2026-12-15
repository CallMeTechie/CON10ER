---
title: Fehlersuche
summary: Einträge nicht sichtbar, TTL und Caching, Port 53 blockiert, Glue fehlt, DNSSEC, die Zwei-Nameserver-Regel und Token-Fehler – Ursachen und Lösungen.
order: 70
related: [dns/delegation, dns/dns-server, dns/wildcard]
open_in: /domains/dns
open_in_label: Domains › DNS & Zertifikate
keywords: [fehler, nicht sichtbar, ttl, cache, port 53, firewall, timeout, servfail, dnssec, ds, glue, token, nat, refused]
updated: 0.3.0
---

## Einträge sind nicht sichtbar {#nicht-sichtbar}

- **Tippfehler:** Prüfe Name und Wert genau. Viele Anbieter hängen den Zonennamen selbst an; trägst du `apps.example.de` als Name ein, entsteht `apps.example.de.example.de`. Trage nur `apps` ein.
- **Falsche Zone:** Der Eintrag muss in der Zone der übergeordneten Domain liegen, bei `apps.example.de` also in `example.de`.
- **Nur bei einigen Resolvern sichtbar:** Das ist normal, solange alte Antworten zwischengespeichert sind (siehe nächster Abschnitt).
- Mit [dns_check](hb:dns/dns-server#assistent) oder der Live-Prüfung siehst du, was jeder Resolver antwortet.

## TTL und Caching {#ttl}

Resolver behalten Antworten so lange wie die TTL, auch negative („gibt es nicht“). Hat ein Resolver vor deiner Änderung gefragt, sieht er den neuen Eintrag erst nach Ablauf. Die Live-Prüfung nennt die Uhrzeit, ab der spätestens alle ihn sehen. Setze TTLs bei Umstellungen vorher auf 300 Sekunden. Den Cache deines eigenen Rechners leerst du z. B. mit `resolvectl flush-caches` (Linux) oder `ipconfig /flushdns` (Windows).

## Port 53 blockiert {#port-53}

Zeigt Schritt 3 „blockiert“ oder „Zeitüberschreitung“:

1. Firewall auf dem Server: `ufw status` bzw. `iptables -L -n`; 53/udp und 53/tcp müssen offen sein.
2. Firewall des Anbieters (Cloud-Firewall, Sicherheitsgruppe) ebenfalls öffnen.
3. Im Container: Port veröffentlicht (`-p 53:53/udp -p 53:53/tcp`) und `NET_BIND_SERVICE` gesetzt? Siehe [In Docker](hb:dns/dns-server#docker).
4. Lauscht schon ein anderer Dienst (z. B. dnsmasq, ein anderer BIND) auf Port 53, kann CON10ER nicht starten; die Meldung nennt „address already in use“.
5. Heimrouter: Port 53 auf den Server weiterleiten. Manche Router beantworten Port 53 selbst oder können kein NAT-Loopback – dann scheitert der Test über die eigene IP, obwohl es von außen klappt.

## UDP geht, TCP nicht {#udp-tcp}

Manche Firewalls lassen für Port 53 nur UDP durch. Große Antworten (viele Einträge, lange TXT-Einträge, Zonentransfer) brauchen aber TCP. Öffne 53/tcp; die Prüfung über öffentliche Resolver nutzt dafür absichtlich eine große Antwort.

## Glue fehlt {#glue}

Ist der NS-Eintrag sichtbar, aber `ns1.apps.example.de` löst nicht auf, fehlen die A/AAAA-Einträge (Glue) in der übergeordneten Zone. Ohne sie können Resolver den Nameserver nicht finden. Siehe [Glue-Einträge](hb:dns/delegation#glue).

## DNSSEC {#dnssec}

Ist deine Domain mit **DNSSEC** signiert, ist das für eine delegierte Subdomain kein Problem, solange du **keinen DS-Eintrag** für `apps.example.de` anlegst: Die Subdomain ist dann einfach unsigniert. CON10ER signiert seine Zonen derzeit nicht. Liegt für die Subdomain ein alter DS-Eintrag vor, entferne ihn, sonst lehnen validierende Resolver (z. B. `1.1.1.1`, `8.8.8.8`) die Antworten mit SERVFAIL ab.

## Zwei-Nameserver-Regel {#zwei-nameserver}

Registrierungsstellen wie die DENIC prüfen bei der Änderung der Nameserver einer **ganzen Domain**, dass mindestens zwei Nameserver in verschiedenen Netzen antworten. Mit nur CON10ER lehnt die Registrierungsstelle die Änderung ab. Für eine delegierte **Subdomain** gilt die Regel nicht. Darum empfehlen wir die Subdomain und einen [zweiten Nameserver](hb:dns/zweiter-nameserver).

## Token-Fehler {#token}

- **„Token ungültig oder ohne Rechte“:** Token neu anlegen, Rechte für DNS bearbeiten vergeben, auf die richtige Zone beschränken.
- **„Zone ist mit diesem Token nicht sichtbar“:** Das Token gehört zu einem anderen Konto oder Projekt (Hetzner: Projekt), oder die Domain heißt dort anders.
- **INWX mit zweitem Faktor:** einen API-Benutzer ohne 2FA anlegen.

## NAT und Container {#nat}

„NAT oder Container-Netz“ in Schritt 3 heißt: Die öffentliche IP liegt nicht auf einer Netzwerkkarte, die CON10ER sieht. Im Container ist das normal; dann muss der Port veröffentlicht sein. Hinter einem Router musst du Port 53 (UDP und TCP) weiterleiten. Ohne öffentliche IPv4 (DS-Lite, CGNAT) bleibt der Wildcard-Weg; die Einträge zeigen ohnehin auf GateControl, der Host nutzt das Gateway im Modus Tunnel.
