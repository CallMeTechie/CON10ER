---
title: Einem Projekt eine Domain geben
summary: Du gibst einem Stack eine Domain, CON10ER schlägt pro Dienst vor, wie er erreichbar ist, legt die Routen an, entfernt nicht mehr nötige Host-Ports und holt die Zertifikate.
order: 5
related: [gatecontrol/anbinden, gatecontrol/gateway, gatecontrol/zertifikate, gatecontrol/probleme, stacks/deploy-und-rollback]
open_in: /stacks
open_in_label: Stacks
keywords: [zusatzname, alias, www, weiterleitung, 301, edge, domain, projekt, stack, dienst, subdomain, hauptdomain, pfad, tcp, nur intern, host-port, ports, datenbank, wildcard, dns, a-eintrag, aaaa, vorschlag, domain zuweisen, mqtt, nextcloud, adminer, routen-login, gateway, gatecontrol]
updated: 0.8.1
questions: Wie gebe ich meinem Projekt eine Domain? | Welche Dienste werden öffentlich, welche bleiben intern? | Warum ist meine Datenbank nicht von außen erreichbar? | Pfad oder Subdomain? | Welche DNS-Einträge brauche ich?
---

## Worum es geht {#worum}

Ein Projekt (ein Stack) besteht meist aus mehreren Containern: der eigentlichen Anwendung, einer Datenbank, vielleicht Redis, einem Worker für Hintergrundjobs und einem Admin-Werkzeug. Von außen erreichbar sein sollen nur einige davon. Du gibst dem Projekt **eine** Domain, zum Beispiel `shop.example.de`, und CON10ER verteilt sie auf die Dienste:

- die Anwendung bekommt die **Hauptdomain** `shop.example.de`,
- eine API oder ein Admin-Werkzeug bekommt eine **Subdomain** wie `api.shop.example.de` oder `admin.shop.example.de`,
- Dienste, die kein HTTP sprechen (etwa MQTT), bekommen einen **TCP-Port** an GateControl,
- Datenbank, Cache und Worker bleiben **nur intern** im Netz des Projekts.

[GateControl](hb:gatecontrol/anbinden) nimmt dann alle Anfragen an und leitet sie über das Gateway des Hosts an den richtigen Container weiter. Die Container brauchen dafür keine eigenen Ports auf dem Host mehr.

## So gehst du vor {#vorgehen}

Es gibt zwei Wege, die dasselbe tun:

- **Stackliste**: In der Spalte **Domain** auf **Domain zuweisen** klicken. Ein Assistent führt in drei Schritten durch: Domain und DNS prüfen, Dienste verteilen, Zusammenfassung.
- **Stack → Tab „Domains“**: Domain eintragen, Vorschlag ansehen, bei Bedarf pro Dienst ändern und unten bei **Vorschau: Was sich ändert** auf **Übernehmen** klicken.

Schritt für Schritt:

1. **Domain eintragen**, zum Beispiel `shop.example.de`. CON10ER zeigt sofort die nötigen DNS-Einträge und prüft live, ob sie schon auf GateControl zeigen.
2. **Gateway und DNS-Ziel** prüfen. Unter **Gateway** steht das Gateway des Hosts mit seinem Modus, unter **DNS-Ziel** die öffentliche IP von GateControl. Hat der Host noch kein Gateway, richte es zuerst ein (siehe [Gateway pro Host](hb:gatecontrol/gateway)).
3. **Vorschlag prüfen**: Pro Dienst siehst du, wie er erreichbar sein soll, unter welcher Adresse und **warum**. Passt etwas nicht, wähle in der Spalte **Erreichbar als** etwas anderes. Mit **anpassen** änderst du die Subdomain, den Pfad oder den Port an GateControl.
4. **Vorschau lesen**: welche Host-Ports wegfallen, welche Routen und Zertifikate dazukommen, welche Container neu erstellt werden.
5. **Übernehmen** (oder im Assistenten **Domain zuweisen**). CON10ER legt die Routen an, schreibt eine neue Revision von compose.yaml ohne die nicht mehr nötigen Host-Ports und deployt sie. Ist ein Backup-Ziel eingerichtet, sichert es den Stack vorher. Die Scan-Richtlinie gilt wie bei jedem Deploy.

Das Deploy siehst du wie gewohnt als Vorgang im Stack; alles steht im Audit-Log.

## Wie CON10ER entscheidet {#entscheidung}

Der Vorschlag kommt aus dem Image, den Ports und der compose.yaml. Die Regeln, in dieser Reihenfolge:

1. **Bekannte interne Dienste bleiben intern.** Datenbanken (postgres, mysql, mariadb, mongo, …), Caches (redis, valkey, memcached), Message-Broker (rabbitmq ohne Verwaltungsoberfläche, nats, kafka) und Suchindizes (elasticsearch, opensearch, meilisearch) werden nur von den anderen Diensten des Projekts genutzt.
2. **Worker ohne Port bleiben intern.** Heißt ein Dienst zum Beispiel `worker`, `cron` oder `queue` und hat keinen Port, macht er Hintergrundjobs.
3. **Admin-Werkzeuge bekommen eine geschützte Subdomain.** adminer, phpMyAdmin, pgAdmin, Grafana und Ähnliche landen unter `admin.<domain>` (Grafana unter `grafana.<domain>`) und bekommen den **Routen-Login (GateControl)**; die Anmeldemethode stellst du in GateControl ein. Rufst du CON10ER von einer öffentlichen Adresse auf, schlägt es zusätzlich eine **IP-Freigabe** für genau diese Adresse vor.
4. **Nicht-HTTP bekommt einen TCP-Port.** MQTT (1883/8883), Mail (25, 465, 587, 993), SSH oder Spieleserver (etwa Minecraft 25565) laufen als TCP-Route. Spricht der Dienst selbst TLS, leitet GateControl die Verbindung unverändert weiter. Spricht er nur Klartext (etwa MQTT auf 1883), schlägt CON10ER **TLS durch GateControl** vor: Geräte verbinden sich verschlüsselt auf 8883, GateControl reicht Klartext an den Dienst.
5. **Webdienste**: Ein Dienst gilt als Webdienst, wenn er einen typischen HTTP-Port hat (80, 8080, 3000, 8000, 5000, …), egal ob unter `ports`, `expose` oder als `EXPOSE` im Image. Die Angabe in der compose.yaml zählt vor der im Image. Der **wahrscheinlichste Hauptdienst** bekommt die Hauptdomain. Dafür sprechen: er veröffentlicht Port 80 oder 443, er heißt `web`, `app`, `frontend`, `nginx` oder `caddy`, und er steht am Anfang der `depends_on`-Kette (er nutzt die anderen, aber niemand nutzt ihn). Alle weiteren Webdienste bekommen eine Subdomain mit ihrem Namen, eine API also `api.<domain>` (Alternative: Pfad `/api`).
6. **Alles andere bleibt intern**, etwa ein unbekannter Port. Die Host-Ports solcher Dienste lässt CON10ER stehen, damit nichts unbemerkt wegbricht.

Selbst festlegen kannst du es mit Labels in der compose.yaml:

```yaml
services:
  shop:
    image: ghcr.io/acme/shop
    labels:
      con10er.domain: main      # dieser Dienst bekommt die Hauptdomain
      con10er.http.port: "8080" # auf diesem Port spricht er HTTP
```

## Beispiele {#beispiele}

### Nextcloud {#nextcloud}

`app` (nextcloud), `db` (mariadb), `redis` (valkey) und `cron` (dasselbe Image, ohne Port).

| Dienst | Erreichbar als | Warum |
|---|---|---|
| app | Hauptdomain `cloud.example.de` | Webdienst auf Port 80, nutzt db und redis |
| db | nur intern | Datenbank |
| redis | nur intern | Cache, nur von app genutzt |
| cron | nur intern | Hintergrundjobs, kein Port |

Ein DNS-Eintrag reicht: `cloud.example.de` A auf die IP von GateControl.

### Shop mit API und Admin {#shop}

`web` (nginx, Port 443 veröffentlicht), `api`, `adminer`, `db` (postgres), `redis`, `worker`.

| Dienst | Erreichbar als | Adresse |
|---|---|---|
| web | Hauptdomain | `https://shop.example.de` |
| api | Subdomain | `https://api.shop.example.de` |
| adminer | Subdomain, Routen-Login | `https://admin.shop.example.de` |
| db, redis, worker | nur intern | – |

Weil zwei Namen unter `shop.example.de` liegen, schlägt CON10ER einen **Wildcard-Eintrag** vor: `shop.example.de` und `*.shop.example.de`, beide als A (und AAAA) auf die IP von GateControl. Die Zertifikate holt GateControl pro Name per HTTP-01 (siehe [Zertifikate](hb:gatecontrol/zertifikate)).

### MQTT-Broker {#mqtt}

`mqtt` (eclipse-mosquitto) bekommt einen TCP-Port: `mqtt.shop.example.de:8883`. Geräte verbinden sich per MQTT über TLS direkt mit dem Broker; GateControl reicht die Verbindung durch. Ein TCP-Port gilt für alle Hosts zusammen; ist 8883 schon vergeben, wählst du mit **anpassen** einen anderen Port.

## Eingang: GateControl oder CON10ER Edge {#eingang}

Was der Assistent anzeigt, hängt vom Eingang ab (Domains › Eingang). Mit **CON10ER Edge** zeigen die DNS-Einträge auf die IP dieses Servers (bzw. die eigene IP des Mandanten), es gibt kein Gateway-Feld, sondern nur den **Host**, und die Zertifikate holt CON10ER Edge selbst: „Zertifikate: CON10ER Edge (HTTP-01 pro Hostname, Wildcard per DNS-01 mit Pro)“. Mit **GateControl** zeigt alles auf GateControl und das Gateway des Hosts. Ist noch **kein Eingang** eingerichtet, werden die Routen nur gespeichert; die Dienste bleiben intern, bis du einen Eingang wählst.

Nach dem **ersten Deploy** eines Stacks ohne Domain bietet CON10ER im Stack direkt **Domains einrichten** an; das öffnet diesen Assistenten.

## Zusatznamen und Weiterleitung {#zusatznamen}

Ein Dienst mit Hauptdomain oder Subdomain kann weitere Hostnamen bekommen, etwa `www.con10er.com` und `con10er.de` neben `con10er.com`. Trag sie im Assistenten im Schritt **Dienste** unter **Zusatznamen** ein (durch Komma getrennt) oder in der Route unter **Zusatznamen**.

- Mit **auf … weiterleiten (301)** (Standard) antworten die Zusatznamen mit einer dauerhaften Weiterleitung auf den Hauptnamen, Pfad und Parameter bleiben erhalten (`https://www.con10er.com/preise` → `https://con10er.com/preise`).
- Ohne Weiterleitung zeigen die Zusatznamen dasselbe wie der Hauptname, Pfad-Routen eingeschlossen.

Jeder Zusatzname bekommt ein eigenes Zertifikat (HTTP-01) und braucht einen eigenen DNS-Eintrag auf denselben Server; der Assistent listet die Einträge mit auf. Ein Zusatzname darf nicht schon Hostname oder Zusatzname einer anderen Route sein. Zusatznamen bedient nur **CON10ER Edge**; mit GateControl antwortet nur der Hauptname (die Route zeigt dann einen Hinweis).

## Pfad oder Subdomain? {#pfad-oder-subdomain}

- **Subdomain** (`api.shop.example.de`) ist fast immer die bessere Wahl: Die Anwendung bekommt Anfragen genau so, wie sie sie erwartet, Cookies und Weiterleitungen funktionieren ohne Anpassung.
- **Pfad** (`shop.example.de/api`) spart einen DNS-Namen. GateControl leitet den Pfad standardmäßig unverändert weiter; die Anwendung muss also unter `/api` antworten (viele APIs tun das). Tut sie das nicht, setz bei dem Dienst den Haken **Präfix entfernen**; dann kommt `/api/x` als `/x` an. Anwendungen, die von sich glauben, unter `/` zu liegen, brauchen dafür eine Einstellung wie „Base URL“.

## Warum Datenbanken intern bleiben {#datenbanken}

Eine Datenbank im Internet ist eines der häufigsten Einfallstore: Scanner probieren rund um die Uhr Standardpasswörter und bekannte Lücken auf Port 5432, 3306 oder 27017. Die Anwendung erreicht die Datenbank auch ohne Host-Port über das Netz des Projekts, unter dem Namen des Dienstes (`db:5432`). Deshalb entfernt CON10ER den Host-Port und warnt dich in der Vorschau: „Wer bisher direkt auf Port 5432 zugegriffen hat, braucht danach einen SSH-Tunnel“.

Brauchst du doch Zugriff von deinem Rechner, nimm einen SSH-Tunnel:

```bash
ssh -L 5432:localhost:5432 du@server   # wenn der Port auf 127.0.0.1 veröffentlicht ist
```

Ports, die nur auf `127.0.0.1` veröffentlicht sind (`127.0.0.1:5432:5432`), lässt CON10ER stehen: Sie sind von außen ohnehin nicht erreichbar.

## Was sich an compose.yaml ändert {#compose}

CON10ER entfernt die Einträge unter `ports` der Dienste, die jetzt über GateControl laufen oder intern bleiben. Kommentare und Reihenfolge bleiben erhalten. Das ergibt eine neue Revision; im Tab **Historie** siehst du den Unterschied und kannst zurückrollen. UDP-Ports und Ports auf `127.0.0.1` bleiben, ebenso Ports, die ein Dienst über UDP und TCP zugleich braucht (z. B. TURN, DNS, SIP). Dienste mit `network_mode: host` kann das Gateway nicht im Projektnetz erreichen; sie bleiben, wie sie sind.

Das Gateway tritt dem Netz des Projekts bei (meist `<stack>_default`). Neu erstellt werden nur die Dienste, deren Ports wegfallen; die anderen laufen ohne Unterbrechung weiter.

## Wenn sich die Dienste ändern {#nachziehen}

Kommt ein Dienst dazu oder fällt einer weg, zeigt der Tab **Domains** einen Hinweis. Mit **Neu vorschlagen** bekommst du den Vorschlag für den aktuellen Stand, prüfst ihn und übernimmst ihn. Routen von Diensten, die es nicht mehr gibt, entfallen dabei.

## Bestehende Routen übernehmen {#bestehende-routen}

Hat ein Dienst des Stacks schon eine Route – angelegt unter **Domains › Routen** oder über die Routen-API (`POST /proxy/routes`) –, zeigt die Stack-Liste deren Hostnamen als Domain (z. B. `support.example.com +5` mit fünf Zusatznamen), und der Tab **Domains** zeigt diese Routen als aktuellen Stand: Hostname, Zusatznamen, Ziel, DNS und Zertifikat. Die Domain ist dann schon eingetragen, statt leer zu sein.

Solange die Routen nicht als Domain des Stacks gespeichert sind, übernimmst du sie mit **Bestehende Route übernehmen**. CON10ER speichert die Entscheidung aus den Routen (Domain = Hostname der Hauptroute, Art, Port, Zusatznamen und Weiterleitung pro Dienst) und lässt alles andere, wie es ist: keine neue Route, kein neues Zertifikat, keine Änderung an compose.yaml, alle Host-Ports bleiben. Wendest du die Domain danach an, baut CON10ER genau dieselben Routen. Einstellungen, die der Domain-Assistent nicht kennt (HTTPS-Weiterleitung, HSTS, Upload-Grenze, WAF, Login-Art, Rate-Limit), bleiben beim Anwenden ebenfalls erhalten.

Passen die Routen nicht zu einer Domain – etwa zwei Hostnamen unterschiedlicher Domains oder zwei Routen für denselben Dienst –, nennt der Tab den Grund; dann richtest du die Domain wie gewohnt ein. Tippst du eine andere Domain ein, warnt der Tab, dass das Anwenden die bestehenden Routen ersetzt oder neue daneben anlegt. Der Assistent nutzt dafür das Werkzeug `domains_adopt`, die REST-API `POST /stacks/{stackId}/domains/adopt`.

## Mit dem Assistenten, über MCP und die REST-API {#assistent}

Der KI-Assistent nutzt dieselben Werkzeuge: `domains_propose` liest den Vorschlag, `domains_apply` wird zu einem Plan mit einzelnen Schritten (Routen, Host-Ports in neuer Revision, Zertifikate, Test aller Adressen mit Rückrollen bei Fehler). Fehlen DNS-Einträge, steht davor ein **DU-Schritt**: Du setzt die Einträge beim Anbieter, CON10ER prüft laufend und macht von selbst weiter, sobald sie sichtbar sind. Den DU-Schritt gibt es nicht, wenn CON10ER die Einträge selbst setzen kann: Liegt die Domain in einer Zone mit API-Token beim Anbieter (**Domains › DNS & Zertifikate**), setzt der Schritt `domains_dns` sie über das Token – im Assistenten „Domain zuweisen“ heißt das **Jetzt setzen**. Ist CON10ER selbst der DNS-Server der Zone, entstehen die Einträge mit den Routen automatisch. Mit **Backup vor Änderungen** in den Regeln kommt ein Backup des Stacks dazu.

Über die REST-API:

```http
POST /api/v1/stacks/{stackId}/domains/proposal   {"domain": "shop.example.de"}
POST /api/v1/stacks/{stackId}/domains            {"domain": "shop.example.de", "apply": "plan"}
```

Mit `"apply": "plan"` ändert sich nichts sofort, es entsteht eine Freigabe-Anfrage. Assistent-Konten können nur so arbeiten.

## Swarm und Kubernetes {#swarm}

Den Assistenten **Domain zuweisen** gibt es für Compose-Stacks auf Docker und Podman. Für Swarm-Stacks und Kubernetes legst du Routen unter **Domains** an: Projekt ist der Stack bzw. der Namespace, Dienst der Dienst des Stacks bzw. der Service. Bei Kubernetes geht das auch direkt auf der Seite **Services & Ingress** mit **Domain zuweisen**. Was jede Plattform dafür braucht (attachable Overlay-Netze, Edge-Agent in `con10er-system`), steht unter [Plattformen und Eingang](hb:hosts/plattformen).

## Fehlersuche {#fehlersuche}

**DNS „zeigt woanders hin“**: Der Name löst auf eine andere IP auf. Prüfe beim Anbieter A und AAAA. Ein alter AAAA-Eintrag auf einen anderen Server ist der häufigste Grund: Browser nutzen dann IPv6 und landen woanders.

**DNS „fehlt“**: Der Eintrag ist noch nicht da oder noch nicht verteilt. Neue Einträge sind meist nach wenigen Minuten sichtbar, bei langer TTL alter Einträge auch erst nach Stunden.

**„kein Gateway“**: Der Host hat noch kein Gateway. Richte es unter **Domains › GateControl** ein (siehe [Gateway pro Host](hb:gatecontrol/gateway)). Bis dahin bleiben die Routen gespeichert, die Dienste aber intern.

**Zertifikat bleibt bei „wird ausgestellt“**: Für HTTP-01 muss Port 80 von außen erreichbar sein und der DNS-Eintrag stimmen. Mehr unter [Probleme und Konflikte](hb:gatecontrol/probleme).

**502 Bad Gateway**: Das Gateway erreicht den Dienst nicht. Läuft der Container? Stimmt der Port (Spalte **Adresse**, Link **anpassen**)? Spricht der Dienst HTTPS statt HTTP, erkennt CON10ER das an Port 443 oder 8443.

**404 von GateControl**: Kein Name passt. Prüfe die Schreibweise der Domain und ob die Route in der Übersicht unter **Domains** steht.

**Konflikt in GateControl**: Der Hostname oder TCP-Port (etwa 8883) ist in GateControl schon vergeben, meist durch eine manuelle Route. Die Zusammenfassung von **Domain zuweisen** zeigt das vorher. Wähle mit **anpassen** einen anderen Namen oder Port (siehe [Konflikte](hb:gatecontrol/probleme#konflikt)).

**„Domain-Vorschlag nicht übernommen“**: Der Stack hat noch keine Domain oder du hast etwas geändert, das noch nicht übernommen ist.
