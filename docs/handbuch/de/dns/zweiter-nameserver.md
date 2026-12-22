---
title: Zweiter Nameserver
summary: Einen zweiten Nameserver per Zonentransfer (AXFR) mit TSIG anbinden, NOTIFY nutzen und prüfen, ob die Serial übereinstimmt – mit BIND-Beispiel.
order: 50
related: [dns/dns-server, dns/delegation, dns/probleme]
open_in: /domains/dns
open_in_label: Domains › DNS & Zertifikate
keywords: [secondary, sekundär, zweiter nameserver, axfr, zonentransfer, tsig, notify, bind, knot, nsd, redundanz, serial]
updated: 0.3.0
---

Mit nur einem Nameserver ist deine Zone weg, sobald der Server ausfällt oder neu startet. Ein **zweiter Nameserver** in einem anderen Netz kopiert die Zone und antwortet weiter. Für eine delegierte Subdomain ist er optional, aber empfohlen; für eine ganze Domain verlangt die Registrierungsstelle zwei.

## Warum und welcher Server? {#warum}

Gut geeignet ist ein günstiger zweiter VPS bei einem anderen Anbieter oder in einem anderen Rechenzentrum, oder ein **Secondary-DNS-Dienst** (viele Anbieter bieten das an). Der zweite Server holt die Zone per **Zonentransfer (AXFR)** von CON10ER und bleibt über **NOTIFY** aktuell.

## Einrichten {#einrichten}

1. Im Assistenten Schritt 5 oder in der Zonenkarte unter **3 · Zweiter Nameserver** trägst du den **Namen** (z. B. `ns2.apps.example.de`) und die **IP-Adressen** des zweiten Servers ein. Nur diese Adressen dürfen die Zone übertragen. Mandanten tragen öffentliche Adressen ein; Adressen im Netz des Servers gehen nur beim Betreiber.
2. Lass **Mit TSIG-Schlüssel absichern** eingeschaltet. Dann braucht ein Transfer zusätzlich zur Adresse den Schlüssel `con10er-axfr.<zone>` (HMAC-SHA256).
3. Richte den zweiten Server ein (Beispiel unten). Den Schlüssel zeigt CON10ER nur auf Anfrage mit **Schlüssel anzeigen**; das steht im Audit-Log.
4. Ergänze beim Anbieter den zweiten NS-Eintrag (`apps NS ns2.apps.example.de.`) und, wenn der Name in der Zone liegt, seine Glue-Einträge.

## BIND als zweiter Server {#bind}

```text /etc/bind/named.conf.local
key "con10er-axfr.apps.example.de" {
  algorithm hmac-sha256;
  secret "…Schlüssel aus CON10ER…";
};

zone "apps.example.de" {
  type secondary;
  primaries { 203.0.113.10 key con10er-axfr.apps.example.de; };
};
```

Danach `named-checkconf` und `rndc reload`. Bei Knot DNS oder NSD heißt das Gegenstück `remote`/`acl` mit demselben Schlüssel. Ältere BIND-Versionen schreiben `type slave;` und `masters`.

## TSIG {#tsig}

TSIG signiert jede Nachricht zwischen den beiden Servern mit einem gemeinsamen Schlüssel. Ohne Schlüssel kann jeder, der eine erlaubte IP vortäuschen oder kapern kann, die Zone abholen. CON10ER nutzt nur moderne Verfahren (HMAC-SHA256/384/512) und erzeugt den Schlüssel selbst; er liegt verschlüsselt in der Datenbank. Für die Aktualisierung von `_acme-challenge` gibt es einen **eigenen** Schlüssel, der keine Transfers darf.

## NOTIFY {#notify}

Ändert sich die Zone, erhöht CON10ER die Serial und schickt dem zweiten Server ein **NOTIFY** – der holt sich die neue Fassung sofort statt erst nach Ablauf der Refresh-Zeit (1 Stunde). Ist NOTIFY aus, gleicht der zweite Server nach der Refresh-Zeit ab.

## Prüfen {#pruefen}

**Testen** im Assistenten schickt ein NOTIFY, fragt den zweiten Server nach der Serial der Zone und zeigt den letzten erfolgreichen Transfer. „Serial stimmt überein“ heißt: Der zweite Server hat den aktuellen Stand. Im letzten Schritt prüft CON10ER außerdem, dass ein Transfer ohne Schlüssel von fremder Adresse verweigert wird.
