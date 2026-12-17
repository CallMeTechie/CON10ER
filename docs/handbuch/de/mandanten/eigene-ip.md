---
title: Eigene IP pro Mandant
summary: Ein Mandant kann eigene öffentliche IP-Adressen bekommen. Du richtest sie am Betriebssystem ein, CON10ER zeigt wie und prüft sie.
order: 30
related: [mandanten/verwalten, dns/weg-waehlen, betrieb/reverse-proxy]
open_in: /settings?tab=network
open_in_label: Einstellungen › Netzwerk
keywords: [eigene ip, ip-adresse, ipv4, ipv6, netplan, ifupdown, interface, zugekaufte ip, failover-ip]
updated: 0.4.0
---

Ohne eigene IP nutzen alle Mandanten die IP-Adresse des CON10ER-Servers. Mit der Edition Provider kann jeder Mandant eigene Adressen bekommen: zugekaufte IPv4-Adressen deines Server-Anbieters oder Adressen aus dem IPv6-Netz (/64) des Servers. Mit dem eigenen Eingang CON10ER Edge antworten die Routen eines Mandanten dann nur auf seiner IP, und seine DNS-Zonen zeigen auf sie.

## Adresse zuordnen {#zuordnen}

Unter **Einstellungen › Netzwerk** stehen alle Adressen, die CON10ER an den Interfaces des Servers findet, mit Familie und Interface. In der Spalte **Mandant** ordnest du eine Adresse einem Mandanten zu. Eine Adresse gehört höchstens einem Mandanten.

## Zugekaufte IP einrichten {#einrichten}

CON10ER ändert das Betriebssystem nicht. Unter **Zugekaufte IP einrichten** trägst du die Adresse ein und wählst den Mandanten. Danach zeigt CON10ER die passende Konfiguration – für Ubuntu (netplan), Debian (ifupdown) oder die Konsole deines Anbieters – und prüft alle 10 Sekunden, ob die Adresse am Interface angekommen ist:

```
netplan try     # nimmt die Änderung nach 120 s zurück, falls die Verbindung abreißt
netplan apply
```

## Prüfung {#pruefung}

**am Interface** heißt: Das Betriebssystem kennt die Adresse. **fehlt am Interface** heißt: Sie ist zugeordnet, aber noch nicht eingerichtet – der Mandant zeigt dann **Prüfen**. Ob CON10ER Edge auf Port 80/443 der Adresse antwortet, zeigt die Spalte **Port 80/443**, sobald Edge der Eingang ist (siehe [CON10ER Edge](hb:domains/edge#ips)).
