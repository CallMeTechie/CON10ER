---
title: Gateway pro Host: Tunnel, Direkt, Lokal
summary: Auf jedem Host, dessen Dienste öffentlich sein sollen, läuft ein kleines Gateway. Der Modus legt fest, wie GateControl es erreicht. Hier steht, welcher Modus passt, wie du das Gateway einrichtest und was die Firewall braucht.
order: 20
related: [gatecontrol/anbinden, gatecontrol/heimserver, gatecontrol/probleme]
open_in: /domains/gatecontrol/gateway
open_in_label: Gateway einrichten
keywords: [gateway, con10er-gateway, modus, tunnel, direkt, lokal, mtls, wireguard, port 8443, firewall, ufw, kopplung, kopplungscode, verbindungstest, probe, herzschlag, projektnetz, docker-dns, con10er-gc, entscheidung]
updated: 0.3.0
questions: Was ist das Gateway? | Welchen Modus soll ich nehmen? | Welchen Port muss ich in der Firewall öffnen? | Was prüft der Verbindungstest? | Kann ich den Modus später ändern?
---

## Was das Gateway ist {#was}

Das **Gateway** ist ein kleiner Container namens `con10er-gateway` auf dem Host. Es nimmt Anfragen von GateControl an und gibt sie an deine Dienste im Projektnetz weiter. Die Dienste findet es per Docker-DNS unter ihrem Namen, zum Beispiel `web.shop-prod_default`.

Damit das sicher bleibt, ist das Gateway sparsam gebaut:

- kein Docker-Socket, kein Host-Netz, schreibgeschütztes Dateisystem;
- es tritt nur den Netzen der Projekte bei, für die es Routen gibt;
- es erreicht nur Adressen in diesen Netzen, nichts anderes auf dem Host.

Ohne Gateway sind die Dienste eines Hosts nur intern erreichbar, auch wenn GateControl verbunden ist. Die Version des Gateways legt CON10ER fest und aktualisiert sie selbst.

## Die drei Modi {#modus}

Der Modus legt fest, wie **GateControl das Gateway erreicht**. Die andere Richtung ist immer gleich: Das Gateway meldet sich per HTTPS bei GateControl, holt seine Einstellungen und schickt alle 30 Sekunden einen Herzschlag.

| Modus | Für | Wie GateControl das Gateway erreicht | Eingehender Port |
|---|---|---|---|
| **Direkt** | VPS oder Server mit fester öffentlicher IP | per mTLS auf einen Port des Hosts (Standard 8443) | ja, einer |
| **Tunnel** | Heimserver ohne öffentliche IPv4 (DS-Lite, CGNAT) | durch einen WireGuard-Tunnel, den das Gateway selbst aufbaut | nein |
| **Lokal** | GateControl läuft auf derselben Maschine | über das Docker-Netz `con10er-gc` | nein |

**Direkt:** Ein einziger Port reicht für alles, für HTTP, die Verwaltung und alle TCP-Routen. GateControl und das Gateway weisen sich mit Zertifikaten gegenseitig aus (mTLS). Wer kein Zertifikat hat, kommt nicht weiter.

**Tunnel:** Das Gateway baut die Verbindung von innen nach außen auf. Du brauchst keine Portfreigabe im Router. Mehr dazu unter [Heimserver ohne feste IP](hb:gatecontrol/heimserver).

**Lokal:** GateControl und das Gateway sprechen im eigenen Docker-Netz `con10er-gc` miteinander. Es gibt keinen Port und keinen Tunnel.

## Welcher Modus passt? {#entscheiden}

CON10ER schlägt den Modus selbst vor. Es vergleicht dafür die öffentliche IP des Hosts mit der von GateControl:

1. Hat der Host **dieselbe** öffentliche IP wie GateControl, läuft GateControl dort. Nimm **Lokal**.
2. Hat der Host eine **eigene feste öffentliche IPv4**, nimm **Direkt**. Das ist der kürzeste Weg.
3. Kennt CON10ER **keine** öffentliche IPv4 des Hosts (Heimnetz, DS-Lite, CGNAT), nimm **Tunnel**.

Beide Wege von außen sind verschlüsselt und gegenseitig ausgewiesen. Direkt öffnet einen Port, Tunnel nicht. Wenn du unsicher bist, ob dein Anschluss eine öffentliche IPv4 hat, lies [Ob du eine öffentliche IPv4 hast](hb:gatecontrol/heimserver#ipv4).

## Gateway einrichten {#einrichten}

Voraussetzung ist eine Verbindung zu GateControl (siehe [GateControl anbinden](hb:gatecontrol/anbinden)). Dann:

1. Öffne **Domains › GateControl** und klicke auf **+ Gateway einrichten**. [In CON10ER öffnen: Gateway einrichten](app:/domains/gatecontrol/gateway)
2. **Host:** Wähle den Host. Hosts mit Swarm oder Kubernetes kannst du noch nicht wählen; für sie folgt ein eigener Weg.
3. **Modus:** Übernimm den Vorschlag oder wähle einen anderen. Bei **Direkt** legst du den Port fest (Standard 8443). Kennt CON10ER die öffentliche IP des Hosts nicht, trägst du sie ein.
4. **Kopplung:** CON10ER erledigt den Rest von selbst (siehe [Kopplung](#kopplung)).
5. **Verbindungstest:** GateControl prüft beide Richtungen (siehe [Verbindungstest](#test)).
6. **Fertig:** Das Gateway läuft. Jetzt kannst du einem Stack auf diesem Host eine Domain geben (siehe [Einem Projekt eine Domain geben](hb:domains/projekt)).

Der KI-Assistent kann dich durch dieselben Schritte führen, auch über MCP und die REST-API.

## Kopplung {#kopplung}

Bei der Kopplung lernen sich Gateway und GateControl kennen. Du musst dabei nichts abtippen. CON10ER macht über das Integrations-Token:

1. das Gateway in GateControl anlegen, mit diesem Host und dem Modus;
2. einen **Kopplungscode** holen. Er gilt 10 Minuten und nur einmal;
3. den Code einlösen und die Zugangsdaten des Gateways (`gateway.env`) verschlüsselt speichern;
4. den Container starten und die Datei in sein Volume schreiben, nie als Umgebungsvariable;
5. bei **Direkt** den Port veröffentlichen. Das Gateway erzeugt seinen Schlüssel selbst und lässt sein Zertifikat von GateControl unterschreiben. Der Schlüssel verlässt den Host nie;
6. das Gateway mit den Projektnetzen verbinden.

Im Assistenten siehst du diese Schritte live. Alle stehen auch im Audit-Log.

## Firewall {#firewall}

Nur im Modus **Direkt** braucht der Host einen offenen Port, Standard 8443. Erlaube ihn am besten nur für die IP-Adressen von GateControl. CON10ER zeigt dir die passenden Regeln für `ufw` an, zum Beispiel:

```bash
ufw allow from 203.0.113.5 to any port 8443 proto tcp
ufw allow from 2001:db8:5::5 to any port 8443 proto tcp
```

Andere Adressen kommen ohnehin nicht weiter, weil das Gateway ein Client-Zertifikat verlangt. Die Regel hält aber Scanner fern. Hat dein Hoster eine eigene Firewall (zum Beispiel bei Hetzner Cloud), gib den Port dort ebenso frei.

Bei **Tunnel** und **Lokal** öffnest du nichts. Das Gateway muss nur GateControl per HTTPS erreichen können, bei Tunnel zusätzlich den WireGuard-Port von GateControl (meist UDP 51820).

## Verbindungstest {#test}

Im Verbindungstest prüft GateControl, ob alles zusammenpasst:

- **Gateway → GateControl:** Das Gateway meldet sich und schickt seinen Herzschlag.
- **GateControl → Gateway:** GateControl erreicht das Gateway über den Modus, mit Laufzeit in Millisekunden.
- **Projektnetze erreichbar:** Das Gateway hängt in den Netzen der Projekte mit Routen. Ohne Routen gibt es noch nichts zu prüfen.
- **Probe-Route:** GateControl ruft eine Testseite über das Gateway ab, so wie bei echten Routen.
- **Port von außen:** nur bei Direkt; GateControl baut eine TLS-Verbindung zum Port auf.

Steht ein Punkt auf **unbekannt**, kann deine Version von GateControl ihn noch nicht prüfen. Den Test wiederholst du später unter **Details** mit **Erneut testen**.

## Nach der Einrichtung {#danach}

Ab jetzt legt CON10ER die Routen für Dienste auf diesem Host in GateControl an und hält sie aktuell. Die DNS-Einträge deiner Domains zeigen auf die IP von **GateControl**, nicht auf den Host. Die Zertifikate holt GateControl (siehe [Zertifikate durch GateControl](hb:gatecontrol/zertifikate)).

In der Tabelle **Gateway pro Host** siehst du für jeden Host Modus, Status, Version, letzten Herzschlag und die Zahl der Routen. Fällt ein Gateway aus, steht es dort auf **offline**, und du bekommst eine Benachrichtigung.

## Modus ändern {#wechseln}

Unter **Details** klickst du auf **Modus ändern**. CON10ER koppelt das Gateway im neuen Modus neu und erstellt den Container neu. Die Routen bleiben. Während des Wechsels sind die Dienste des Hosts kurz nicht erreichbar.

Von **Tunnel** nach **Direkt** geht nur, wenn keine UDP-Routen auf das Gateway zeigen.

## Gateway entfernen {#entfernen}

Unter **Details** klickst du auf **Gateway entfernen**. CON10ER löscht das Gateway in GateControl mit seinen Routen und den Container samt Volume auf dem Host. Die Routen bleiben in CON10ER gespeichert. Die Dienste des Hosts sind danach nur noch intern erreichbar, bis du wieder ein Gateway einrichtest.

## Updates {#updates}

Die Version des Gateways gehört zu CON10ER. Nach einem Update von CON10ER spielt es die passende Version auf allen Hosts ein; in der Tabelle steht dann kurz **Update läuft** und die Versionen davor und danach. GateControl selbst aktualisiert Container-Gateways nicht.
