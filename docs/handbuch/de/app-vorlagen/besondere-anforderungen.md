---
title: Apps mit besonderen Anforderungen
summary: UDP-Ports, Port 53, Firewall, USB-Geräte und Host-Netz – was Pi-hole, AdGuard Home, WireGuard, Zigbee2MQTT, Home Assistant und Co. vom Host brauchen und wie du es sicher einrichtest.
order: 25
runtimes: [docker]
related: [app-vorlagen/installieren, domains/edge, dns/dns-server, betrieb/haertung]
open_in: /apps
open_in_label: Apps
keywords: [udp, port 53, dns, pi-hole, adguard, wireguard, wg-easy, zigbee2mqtt, displix, turn, usb, home assistant, host-netz, mdns, firewall, ufw, nftables, systemd-resolved, port belegt]
updated: 0.11.0
questions: Kann CON10ER UDP-Ports freigeben? | Warum startet Pi-hole nicht, weil Port 53 belegt ist? | Wie gebe ich einen USB-Stick an einen Container weiter?
---

Die meisten Apps des Katalogs sind Webanwendungen: Du erreichst sie über eine Domain, CON10ER Edge kümmert sich um HTTPS. Einige Apps brauchen mehr vom Host – einen UDP-Port, Port 53, ein USB-Gerät oder das Netz des Hosts. Die Installationsseite dieser Apps zeigt dazu einen Hinweis mit einem Link hierher.

## Edge oder direkter Host-Port {#edge}

[CON10ER Edge](hb:domains/edge) leitet **HTTP, HTTPS und TCP** an die Dienste weiter. **UDP leitet Edge nicht weiter.** Alles, was UDP spricht (DNS, WireGuard, Medien-Streaming per DLNA), erreichst du nur über einen **direkten Host-Port**: Der Port wird mit `ports:` in der compose.yaml veröffentlicht und der Host nimmt die Pakete selbst an.

Die Vorlagen machen solche Ports zu Feldern im Formular. Hinter jedem Host-Port-Feld steht, welches Protokoll es öffnet (`TCP`, `UDP` oder `TCP+UDP`) und auf welchen Port im Container es zeigt. Ein leeres Feld veröffentlicht nichts.

| Weg | Protokolle | Wer nimmt an | Wann |
|---|---|---|---|
| Domain über Edge | HTTP/HTTPS, TCP-Routen | CON10ER-Server | Weboberflächen, Git über SSH, MQTT |
| Direkter Host-Port | TCP und UDP | der Host des Stacks | DNS, WireGuard, alles mit UDP |

## UDP-Ports {#udp}

Einen UDP-Port gibst du frei, indem du im Host-Port-Feld der App eine Portnummer einträgst – z. B. `51820` bei WireGuard. CON10ER schreibt daraus `"51820:51820/udp"` in die Stack-Datei. Damit Pakete ankommen, muss der Port zusätzlich in der [Firewall](#firewall) des Hosts und gegebenenfalls am Router oder beim Anbieter offen sein.

## Port 53 (DNS) {#port-53}

Pi-hole und AdGuard Home beantworten DNS-Anfragen auf **Port 53, UDP und TCP**. Auf Debian und Ubuntu belegt `systemd-resolved` diesen Port bereits mit einem lokalen Stub (`127.0.0.53:53`). Docker kann Port 53 dann nicht auf allen Adressen veröffentlichen und der Stack startet mit „address already in use“.

So schaltest du den Stub ab (auf dem Host des Stacks, als root):

```bash Debian/Ubuntu
mkdir -p /etc/systemd/resolved.conf.d
printf '[Resolve]\nDNSStubListener=no\n' > /etc/systemd/resolved.conf.d/no-stub.conf
ln -sf /run/systemd/resolve/resolv.conf /etc/resolv.conf
systemctl restart systemd-resolved
ss -tulpn | grep ':53 '   # darf jetzt nichts mehr zeigen
```

Der Host löst Namen danach weiter über die DNS-Server auf, die `systemd-resolved` kennt; nur der lokale Stub fällt weg. Trag den DNS-Port erst danach im Formular ein (Feld „Host-Port DNS“, Standard leer).

## CON10ERs eigener DNS-Server {#con10er-dns}

Verwaltest du [DNS-Zonen in CON10ER](hb:dns/dns-server), lauscht der CON10ER-Server selbst auf Port 53 (`CON10ER_DNS_LISTEN`, Standard `:53`), sobald es eine Zone gibt, für die er zuständig ist. Laufen Pi-hole oder AdGuard Home auf **derselben Maschine** wie der CON10ER-Server, kommen sich beide in die Quere. Du hast drei Wege:

- **Anderer Host:** Installiere Pi-hole bzw. AdGuard Home auf einem anderen Host (z. B. dem Rechner im Heimnetz). Das ist der einfachste Weg.
- **DNS-Server von CON10ER abschalten:** Nutzt du keine Zonen in CON10ER, setze `CON10ER_DNS=off` und starte den Server neu.
- **DNS-Server von CON10ER verschieben:** Setze `CON10ER_DNS_LISTEN=:5353` (oder eine feste Adresse wie `203.0.113.10:53`) und leite Port 53 der öffentlichen Adresse dorthin weiter, wie unter [In Docker](hb:dns/dns-server#docker) beschrieben. Pi-hole veröffentlicht Port 53 in der Vorlage auf allen Adressen – die beiden Dienste brauchen also unterschiedliche Ports oder Adressen.

## Firewall {#firewall}

Ein veröffentlichter Port muss am Host und – bei Servern im Rechenzentrum – in der Firewall des Anbieters offen sein. Gib ihn nur für die Netze frei, die ihn brauchen.

```bash ufw (Heimnetz 192.168.1.0/24)
ufw allow from 192.168.1.0/24 to any port 53 proto udp
ufw allow from 192.168.1.0/24 to any port 53 proto tcp
ufw allow 51820/udp
```

```bash nftables
nft add rule inet filter input ip saddr 192.168.1.0/24 udp dport 53 accept
nft add rule inet filter input ip saddr 192.168.1.0/24 tcp dport 53 accept
nft add rule inet filter input udp dport 51820 accept
```

**Wichtig bei Docker:** Von Docker veröffentlichte Ports gehen an den Eingangsregeln von `ufw` vorbei, weil Docker eigene Regeln in die Kette `DOCKER-USER`/`FORWARD` schreibt. Ein „deny“ in `ufw` schützt einen veröffentlichten Container-Port deshalb **nicht**. Auf einem Server mit öffentlicher IP schränkst du solche Ports in der Kette `DOCKER-USER` oder in der Firewall des Anbieters (Cloud-Firewall, Sicherheitsgruppe) ein – oder veröffentlichst sie dort gar nicht.

## Kein offener Resolver {#offener-resolver}

Ein DNS-Resolver, der Anfragen aus dem ganzen Internet beantwortet, wird innerhalb von Stunden für **Verstärkungsangriffe** missbraucht: Angreifer schicken kleine Anfragen mit gefälschter Absenderadresse, dein Server schickt große Antworten an das Opfer. Betreibe Pi-hole und AdGuard Home deshalb **nur im Heimnetz oder im VPN**:

- Port 53 nicht auf einer öffentlichen IP freigeben, sondern nur für das LAN ([Firewall](#firewall)).
- Unterwegs fragst du deinen Resolver über ein VPN, z. B. [WireGuard](#wireguard): Trag in wg-easy als DNS die interne Adresse von Pi-hole ein.
- Die Weboberfläche läuft über eine Domain mit Anmeldung; der DNS-Port braucht keine Domain.

## WireGuard (wg-easy) {#wireguard}

WireGuard spricht **UDP**, Standardport **51820**. Die Vorlage veröffentlicht diesen Port (Feld „Host-Port WireGuard“) und braucht dafür:

- **Fähigkeiten** `NET_ADMIN` und `SYS_MODULE` – der Container richtet die Schnittstelle `wg0` und die Weiterleitung ein.
- **sysctl** `net.ipv4.ip_forward=1` und `net.ipv4.conf.all.src_valid_mark=1` (setzt die Vorlage für den Container).
- Einen **Kernel mit WireGuard** (alle aktuellen Linux-Kernel ab 5.6).
- Den Port **51820/udp offen** in Host-Firewall, Router (Portweiterleitung) bzw. Cloud-Firewall.
- Eine **öffentliche Adresse** (Feld „Öffentlicher Host“), unter der die Geräte den Server erreichen – eine IP oder ein DNS-Name, der auf den Host zeigt.

Die Weboberfläche von wg-easy läuft über eine Domain mit HTTPS; der VPN-Verkehr läuft direkt über den UDP-Port, nicht über Edge.

## USB-Geräte (Zigbee2MQTT und andere) {#usb}

Zigbee2MQTT spricht mit einem **Zigbee-Adapter** – meist ein USB-Stick, manchmal ein Netzwerk-Adapter. Ein USB-Gerät gibt Docker mit `devices:` an den Container weiter; die Vorlage macht daraus das Feld „USB-Gerät auf dem Host“.

- **Welcher Host:** Der Stick steckt an dem Host, auf dem der Stack läuft. Wähle beim Installieren genau diesen Host.
- **Welcher Pfad:** Nimm den stabilen Pfad unter `/dev/serial/by-id/`, nicht `/dev/ttyUSB0` – die Nummern wechseln beim Neustart. Auf dem Host zeigt `ls -l /dev/serial/by-id/` die Geräte.
- **Rechte:** Das Gerät gehört meist der Gruppe `dialout`. Der Container von Zigbee2MQTT läuft standardmäßig als root und darf darauf zugreifen; läuft er als anderer Benutzer, braucht er die Gruppe (`group_add: [dialout]`).
- **Netzwerk-Adapter:** Lass das Feld leer und trag im Einrichtungsassistenten von Zigbee2MQTT die Adresse ein (z. B. `tcp://192.168.1.20:6638`).

Ändert sich der Pfad (anderer Stick, anderer Port), passt du ihn in den Werten des Stacks an und deployst neu.

## DispliX {#displix}

DispliX ist ein kommerzielles Produkt. Sein Image `callmetechie.de/displix-server` ist **privat**: Laden lässt es sich nur mit einem gültigen Lizenzschlüssel.

**Vor dem Installieren** legst du im [Tresor](hb:schwachstellen/registries#hinzufuegen) einen **Registry-Zugang** an:

| Feld | Wert |
|---|---|
| Registry | `callmetechie.de` |
| Benutzername | `lizenz` |
| Passwort | dein Lizenzschlüssel (`DPLX-…`) |
| Registry-Nutzung | **Für Image-Pulls**, für Scans auch **Für Schwachstellen-Scans** |

Prüf ihn mit **… › Anmeldung testen**. Er gilt für alle Hosts des Mandanten; auf dem Host selbst musst du dich nicht anmelden. Fehlt der Zugang oder ist die Lizenz abgelaufen, bricht der Deploy beim Laden des Images ab. Leg ihn dann an und deploye den Stack noch einmal.

**Nach dem Installieren** gibst du in DispliX zuerst den Lizenzschlüssel ein; vorher ist keine Anmeldung möglich. Melde dich gleich danach mit `admin@displix.local` und dem Passwort `displix` an. Dieses Passwort ist öffentlich bekannt; DispliX verlangt sofort eine eigene E-Mail-Adresse und ein neues Passwort.

**DispliX Share** (Bildschirm teilen) ist ausgeschaltet. Schaltest du es ein, startet ein Relay (TURN), das nicht über Edge läuft:

- Trag die **öffentliche IPv4 des Hosts** ein. Ohne sie lehnt CON10ER den Stack ab, damit die Ports nicht auf allen Adressen offen stehen.
- Öffne **UDP 3478**, **TCP 3478** und **UDP 49160–49200** in der Firewall des Hosts und beim Anbieter. Diese Ports sind fest, deshalb passt nur ein DispliX mit Share auf jede öffentliche Adresse.
- Soll die Teilen-Seite einen eigenen Namen haben (z. B. `share.example.de`), trag ihn ein und leg ihn nach dem Installieren als Zusatznamen der Domain an.

## Home Assistant und das Host-Netz {#home-assistant}

Die Vorlage startet Home Assistant im normalen Projektnetz. Das reicht für alles, was Home Assistant per IP oder Cloud anspricht. Geräte, die sich per **Multicast** melden (mDNS/Zeroconf, SSDP/UPnP, z. B. Chromecast, Sonos, HomeKit) oder **Bluetooth** brauchen, findet Home Assistant nur im **Netz des Hosts**.

Willst du das, ändere nach der Installation die Stack-Datei: beim Dienst `homeassistant` `network_mode: host` eintragen und den Block `ports:` entfernen. Home Assistant ist dann direkt unter `http://<host>:8123` erreichbar. Eine Domain über Edge setzt das Projektnetz voraus; mit Host-Netz nutzt du den direkten Port oder einen eigenen Reverse-Proxy. Hinter einer Domain braucht `configuration.yaml` außerdem `http: use_x_forwarded_for: true` und `trusted_proxies`.

## Port belegt? {#port-belegt}

### Die Portprüfung {#portpruefung}

CON10ER prüft Host-Ports, bevor etwas startet: auf der Installationsseite einer App live, während du die Portnummer eintippst, beim Klick auf **Installieren** noch einmal auf dem Server und im Stack unter **Prüfen & deployen**. Geprüft wird je Host und je Protokoll – ein Feld mit `TCP+UDP` ergibt zwei Prüfungen. Im Stack zählen alle Einträge unter `ports:`, auch `/udp`, Bereiche wie `9000-9002:9000-9002` und feste Adressen wie `127.0.0.1:8080:80`.

So geht CON10ER vor:

1. **Container des Hosts:** Hält ein laufender Container den Port (gleiches Protokoll, dieselbe oder eine überlappende Adresse – `0.0.0.0` überlappt jede), ist er belegt. Darfst du die Container des Hosts sehen, nennt die Prüfung den Container und verlinkt ihn bzw. seinen Stack; sonst heißt es nur „belegt durch einen anderen Container“. Container des Stacks selbst zählen nicht – ein Deploy ersetzt sie.
2. **CON10ER selbst:** Auf dem Rechner des Servers kennt CON10ER seine eigenen Ports: die Oberfläche (`CON10ER_LISTEN`, eigenes HTTPS), [Edge](#edge) mit 80/443 und den TCP-Routen und den [DNS-Server](#con10er-dns) auf 53, sobald er lauscht.
3. **Programme außerhalb von Docker:** Für Ports, die kein Container hält, startet CON10ER kurz einen Prüf-Container (das Hilfs-Image des Datei-Browsers, Befehl `true`), der genau diese Ports veröffentlicht. Docker bindet sie dabei wie beim echten Deploy; meldet es „address already in use“, hält ein Programm auf dem Host den Port – etwa `systemd-resolved`, ein Webserver oder `dnsmasq`. Der Container wird sofort wieder entfernt. Das läuft über die Docker-API des Hosts und funktioniert deshalb auf diesem Server, auf Agent-Hosts und auf TCP-Hosts gleich.

Die Zustände:

| Zustand | Bedeutung | Installieren |
|---|---|---|
| **frei** | Nichts hält den Port; Docker kann ihn binden. | möglich |
| **belegt** | Ein Container, CON10ER oder ein Programm hält ihn sicher – der Deploy würde abbrechen. Die Prüfung schlägt den nächsten freien Port vor (**Nächsten freien Port vorschlagen**). | gesperrt, bis du einen anderen Port wählst oder ihn freigibst |
| **unbekannt** | CON10ER konnte nicht prüfen: Host offline, Prüf-Container abgeschaltet (`CON10ER_PORT_PROBE=off`), Swarm oder Kubernetes. Container des Hosts sind trotzdem berücksichtigt. | möglich |
| **von diesem Stack** | Ein Container desselben Stacks hält ihn (nur im Stack). | möglich |

Hinweise wie [Port 53](#port-53), Ports unter 1024, [UDP](#udp) mit [Firewall](#firewall) oder die Ports von [Edge](#edge) sperren nie – sie erklären nur, was du am Host noch einrichten musst. Im Stack sperrt die Prüfung den Deploy nicht, zeigt einen belegten Port aber in **Prüfen & deployen** an.

### Selbst nachsehen {#selbst-nachsehen}

Bricht ein Deploy trotzdem mit „address already in use“ oder „port is already allocated“ ab (z. B. weil sich der Host seit der Prüfung geändert hat), nutzt schon etwas anderes den Port:

1. Wer belegt ihn? Auf dem Host: `ss -tulpn | grep ':53 '` (Port anpassen) und `docker ps --format '{{.Names}}\t{{.Ports}}'`.
2. **Port 53:** meist `systemd-resolved` ([Stub abschalten](#port-53)), `dnsmasq` oder [CON10ERs eigener DNS-Server](#con10er-dns).
3. **Ports 80/443:** Die gehören CON10ER Edge bzw. dem Reverse-Proxy. Web-Apps brauchen keinen Host-Port – nutze eine Domain.
4. Ein anderer Stack nutzt denselben Port: Wähle im Formular eine andere Portnummer (z. B. `5380` statt `53` für eine zweite Weboberfläche) oder entferne den Port dort.
5. Danach im Stack **Deployen** – der Entwurf bleibt erhalten.
