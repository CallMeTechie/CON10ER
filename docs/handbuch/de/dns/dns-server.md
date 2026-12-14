---
title: CON10ER als DNS-Server
summary: Schritt für Schritt eine Subdomain an CON10ER delegieren – Port 53, Docker, Einträge beim Anbieter, Live-Prüfung, Test, Einträge der Zone und DNS-01.
order: 40
related: [dns/delegation, dns/zweiter-nameserver, dns/probleme]
open_in: /domains/dns/new
open_in_label: DNS einrichten
keywords: [nameserver, autoritativ, port 53, delegation, ns, glue, docker, net_bind_service, rfc 2136, tsig, dns-01, serial]
updated: 0.3.0
---

CON10ER bringt einen eigenen, **autoritativen** DNS-Server mit. Er beantwortet nur deine Zonen, löst keine fremden Namen auf (kein offener Resolver) und begrenzt Antworten, damit niemand ihn für Angriffe missbrauchen kann. Der Assistent **DNS einrichten** führt dich in sechs Schritten durch. [In CON10ER öffnen: DNS einrichten](app:/domains/dns/new)

## Voraussetzungen {#voraussetzungen}

- Eine Domain, die dir gehört, bei einem Anbieter, der **NS-Einträge für Subdomains** erlaubt (fast alle).
- Ein Server mit **öffentlicher IP**, am besten fest. Hinter DS-Lite oder CGNAT geht dieser Weg nicht.
- **Port 53** über **UDP und TCP** von außen erreichbar.
- Das Recht `dns:manage`.

## Port 53 freigeben {#port-53}

Der DNS-Server lauscht standardmäßig auf Port 53 (`CON10ER_DNS_LISTEN=:53`), sobald es eine Zone gibt, für die CON10ER zuständig ist. UDP braucht es für normale Anfragen, TCP für große Antworten und Zonentransfers. Gib beides in jeder Firewall frei, etwa mit `ufw`:

```bash Auf dem Server als root
ufw allow 53/udp
ufw allow 53/tcp
```

Nutzt du zusätzlich eine Firewall deines Anbieters (z. B. Hetzner Cloud Firewall), öffne dort ebenfalls 53 UDP und TCP eingehend. Auf vielen Linux-Systemen belegt `systemd-resolved` die Adresse `127.0.0.53:53` – das stört nicht, solange CON10ER auf der öffentlichen Adresse oder auf `:53` lauschen kann. Lässt sich der Port nicht öffnen, zeigt Schritt 3 den Grund.

## In Docker {#docker}

Läuft CON10ER im Container, veröffentliche Port 53 für beide Protokolle. Ports unter 1024 darf ein Prozess nur mit der Fähigkeit `NET_BIND_SERVICE` öffnen; im offiziellen Image läuft der Server ohne Root-Rechte, darum gibst du sie mit:

```yaml docker-compose.yml
services:
  con10er:
    ports:
      - "53:53/udp"
      - "53:53/tcp"
    cap_add:
      - NET_BIND_SERVICE
```

Alternativ lässt du CON10ER auf einem hohen Port lauschen (`CON10ER_DNS_LISTEN=:5353`) und veröffentlichst `"53:5353/udp"` und `"53:5353/tcp"`. Ganz abschalten kannst du den DNS-Server mit `CON10ER_DNS=off`.

## Schritt 1 und 2: Weg und Zone {#zone}

Wähle **CON10ER als DNS-Server** und dann die Zone. Wir empfehlen eine Subdomain wie `apps.example.de`; warum, steht unter [Warum eine Subdomain?](hb:dns/delegation#subdomain). Mit **Weiter: Voraussetzungen prüfen** legt CON10ER die Zone an (noch im Zustand „Einrichtung läuft“) und merkt sich die öffentliche IP des Servers als Adresse von `ns1.apps.example.de`.

## Schritt 3: Voraussetzungen prüfen {#pruefung}

CON10ER prüft alle 10 Sekunden:

- **Öffentliche IP gefunden:** über Abfragen bei Cloudflare und Google, unter welcher Adresse der Server im Internet erscheint. Liegt diese IP nicht auf einer Netzwerkkarte des Servers, steht er hinter NAT oder in einem Container-Netz – dann muss Port 53 weitergeleitet sein.
- **Port 53 ist frei:** der DNS-Server lauscht.
- **Port 53/UDP und /TCP von außen erreichbar:** Vor der Delegation kann CON10ER nur sich selbst über seine öffentliche IP fragen. Das deckt viele Firewall-Probleme auf, ist aber kein Beweis, dass das Internet den Server erreicht (manche Router leiten solche Anfragen anders). Sobald die Delegation steht, prüft CON10ER echt von außen: Es stellt einen einmaligen Testnamen bereit und lässt ihn von `1.1.1.1` und `8.8.8.8` auflösen. Für TCP ist die Antwort absichtlich größer als ein UDP-Paket, sodass die Resolver auf TCP wechseln müssen.

> [!HINWEIS]
> Funktioniert der Test über die eigene IP nicht, obwohl die Firewall offen ist (häufig bei Heimroutern ohne „NAT-Loopback“), kannst du mit **Trotzdem weiter** fortfahren. Die echte Prüfung folgt in Schritt 4 und 6.

## Schritt 4: Beim Anbieter eintragen {#anbieter}

Trage bei dem Anbieter, bei dem `example.de` liegt, die angezeigten Einträge ein – mit TTL 300:

```text In der Zone example.de
apps        NS    ns1.apps.example.de.
ns1.apps    A     203.0.113.10
ns1.apps    AAAA  2001:db8:10::10
```

Der Assistent zeigt Anleitungen für Hetzner, INWX, IONOS, Cloudflare, Strato und andere. Zwei Besonderheiten:

- **Cloudflare:** Stell die A- und AAAA-Einträge für `ns1.apps` auf **Nur DNS** (graue Wolke).
- **Strato:** NS-Einträge gibt es dort für Subdomains; lege `apps` und `ns1.apps` als Subdomains an.

Ist die übergeordnete Zone selbst in CON10ER mit API-Token eingerichtet (Wildcard-Weg), trägt **Per API eintragen** die Delegation für dich ein.

Die **Live-Prüfung** fragt alle 30 Sekunden `1.1.1.1`, `8.8.8.8`, `9.9.9.9`, OpenDNS und einen Nameserver der übergeordneten Zone. Pro Eintrag siehst du „sichtbar bei 3 von 5“, und wenn ein Resolver noch eine alte Antwort hat, bis wann sie spätestens abläuft. Du kannst die Seite schließen: CON10ER prüft im Hintergrund weiter und meldet über deine [Benachrichtigungen](hb:betrieb/benachrichtigungen), sobald die Delegation sichtbar ist.

## Schritt 5 und 6: Testen {#test}

Den optionalen **zweiten Nameserver** beschreibt [Zweiter Nameserver](hb:dns/zweiter-nameserver). Im letzten Schritt fragt CON10ER die Zone von außen ab wie ein fremder Rechner: SOA und NS über öffentliche Resolver, einen Projekt-Eintrag, einen Testeintrag und einen Zonentransfer ohne Schlüssel – der muss **verweigert** werden. Mit **Fertig** ist die Zone eingerichtet.

## Einträge der Zone {#eintraege}

In **Domains › DNS & Zertifikate** zeigt die Karte der Zone alle Einträge:

- **Aus Projekten:** Bekommt ein Stack eine Domain unter der Zone (eine Route unter **Domains**), legt CON10ER A- und AAAA-Einträge selbst an und entfernt sie wieder. Sie zeigen auf den Host, dessen Proxy die Domain ausliefert: auf die öffentlichen Adressen, die du auf der Proxy-Karte des Hosts (oder im Assistenten „Domain zuweisen“) hinterlegt hast; ohne sie bei Hosts auf diesem Server auf die Adressen der Zone, bei Hosts mit TCP-Verbindung auf deren öffentliche IP. Hosts hinter dem Agenten brauchen eine hinterlegte Adresse. Hat ein Host einen **Tunnel**, wird jeder HTTP-Name stattdessen ein CNAME auf `<Tunnel-ID>.cfargotunnel.com`. Das funktioniert nur, wenn die Zone bei Cloudflare liegt (dort als „proxied“); bei einer Zone von CON10ER zeigt die Übersicht dafür eine Warnung. Weil CON10ER diese Einträge selbst setzt, gibt es beim Zuweisen einer Domain unter dieser Zone keinen Schritt „DU: DNS-Einträge setzen“.
- **Manuell:** eigene Einträge vom Typ A, AAAA, CNAME, TXT oder CAA, z. B. ein CAA-Eintrag `0 issue "letsencrypt.org"`.
- **Zertifikat:** kurzlebige `_acme-challenge`-Einträge für DNS-01; sie verschwinden von selbst.

Bei jeder Änderung erhöht CON10ER die **Serial** (Schema JJJJMMTTnn) und benachrichtigt den zweiten Nameserver.

## Zertifikate per DNS-01 {#dns-01}

Für Wildcard-Zertifikate wie `*.apps.example.de` beantwortet CON10ER die DNS-01-Prüfung selbst: Die Zertifikatsverwaltung schreibt den TXT-Eintrag über **RFC 2136** (dynamische Updates), abgesichert mit dem TSIG-Schlüssel `con10er-acme.<zone>`. Der Server nimmt Updates nur mit diesem Schlüssel an und nur für TXT-Einträge unter `_acme-challenge`. Der Proxy läuft in einem eigenen Container und muss den DNS-Server dafür erreichen:

- **Proxy auf diesem Server** (Host „lokal“): CON10ER schickt die Updates direkt, ohne Umweg über das Internet. Läuft CON10ER selbst als Container in einem eigenen Netzwerk, tritt der Proxy diesem Netzwerk bei und nutzt den Container-Namen und den Port aus `CON10ER_DNS_LISTEN`; läuft CON10ER direkt auf dem Host (oder im Host-Netzwerk), nutzt der Proxy `host.docker.internal` (das Host-Gateway). Lauscht der DNS-Server nur auf `127.0.0.1`, geht das nicht, dann gilt die öffentliche Adresse.
- **Proxy auf einem anderen Host:** über die öffentliche IP der Zone auf Port 53.
- Mit `CON10ER_DNS_ACME_NAMESERVER` (z. B. `172.18.0.1:53`) gibst du die Adresse für alle Hosts fest vor.

## Mit dem KI-Assistenten {#assistent}

Der Assistent kann denselben Ablauf im Chat, über MCP oder die REST-API erledigen: `dns_server_status` und `dns_check` prüfen, `dns_zone_create` legt die Zone an. Den Eintrag beim Anbieter plant er als Schritt für dich („DU“); der Plan macht von selbst weiter, sobald die Delegation bei den Nameservern der übergeordneten Zone sichtbar ist. Jede Änderung braucht deine Freigabe. Die Werkzeuge stehen in [Werkzeuge und Freigaben](hb:assistent/freigaben).
