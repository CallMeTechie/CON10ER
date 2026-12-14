---
title: Ohne öffentliche IPv4: Tunnel
summary: Heimserver hinter DS-Lite oder CGNAT sind von außen nicht erreichbar. Ein Cloudflare Tunnel dreht die Richtung um – Schritt für Schritt eingerichtet, mit Live-Prüfung und Fehlersuche.
order: 35
related: [domains/proxy, domains/zertifikate, domains/probleme]
open_in: /domains/proxy/tunnel
open_in_label: Tunnel einrichten
keywords: [tunnel, cloudflare, cloudflared, cloudflare tunnel, ds-lite, cgnat, carrier-grade nat, ipv4, ipv6, heimserver, nas, raspberry pi, portfreigabe, router, fritzbox, zero trust, public hostname, cfargotunnel, 7844, quic]
updated: 0.3.0
questions: Mein Anschluss hat DS-Lite – wie mache ich meine Domains erreichbar? | Wie finde ich heraus, ob ich eine öffentliche IPv4 habe? | Warum bekomme ich hinter dem Tunnel kein Let’s-Encrypt-Zertifikat? | Der Tunnel bleibt auf „Verbindet“ – was tun?
---

## Worum es geht {#worum}

Damit Besucher eine Domain wie `cloud.example.de` erreichen, muss ihre Anfrage bis zu deinem Host kommen. Bei einem Server im Rechenzentrum ist das einfach: Er hat eine **öffentliche IPv4-Adresse**, der DNS-Eintrag zeigt darauf, und der Proxy nimmt die Anfragen auf Port 80 und 443 an.

Zu Hause klappt das oft nicht. Viele Anschlüsse haben gar keine eigene öffentliche IPv4 mehr:

- **DS-Lite** (Dual-Stack Lite, verbreitet bei Kabel- und Glasfaseranschlüssen): Dein Router bekommt eine echte IPv6, aber für IPv4 teilt er sich eine Adresse mit vielen anderen Kunden. Eine Portfreigabe für IPv4 im Router bringt nichts, weil die Anfragen nie bei deinem Router ankommen.
- **CGNAT** (Carrier-Grade NAT, häufig bei Mobilfunk, LTE/5G-Routern und manchen DSL-Anbietern): Der Anbieter setzt ein zweites NAT vor deinen Router. Auch hier kommt von außen niemand durch.

Ein **Tunnel** dreht die Richtung um: Ein kleines Programm auf deinem Host, **cloudflared**, baut von innen eine Verbindung zu **Cloudflare** auf. Besucher rufen deine Domain bei Cloudflare auf, und Cloudflare schickt die Anfrage durch diese bestehende Verbindung zu deinem Host. Du brauchst dafür keine Portfreigabe, keine öffentliche IP und kein DynDNS.

CON10ER richtet das für dich ein: Es startet cloudflared als Container `con10er-tunnel` neben dem Proxy und leitet alles an den Proxy weiter. Der verteilt die Anfragen wie gewohnt an deine Projekte. [In CON10ER öffnen: Tunnel einrichten](app:/domains/proxy/tunnel)

## Bin ich betroffen? {#pruefen}

So findest du in zwei Minuten heraus, ob dein Host eine öffentliche IPv4 hat:

1. Öffne die Oberfläche deines Routers (bei einer FRITZ!Box: **Internet → Online-Monitor**) und suche die **IPv4-Adresse** der Internetverbindung.
2. Führe auf dem Host diesen Befehl aus. Er zeigt die IPv4, mit der dein Anschluss im Internet auftritt:

   ```
   curl -4 https://ifconfig.co
   ```

3. Vergleiche:
   - **Beide Adressen gleich:** Du hast eine öffentliche IPv4. Gib im Router die Ports 80 und 443 an den Host frei; einen Tunnel brauchst du nicht.
   - **Der Router zeigt keine IPv4 oder nennt „DS-Lite“:** kein öffentliches IPv4 – nimm den Tunnel.
   - **Die Adresse im Router beginnt mit `100.64.` bis `100.127.`:** CGNAT – nimm den Tunnel.
   - **Die Adresse im Router ist privat** (`10.…`, `172.16.…` bis `172.31.…`, `192.168.…`) **oder unterscheidet sich von der Ausgabe:** Ein zweiter Router oder der Anbieter steht davor. Hast du keinen Zugriff auf das vordere Gerät, nimm den Tunnel.

Manche Anbieter geben dir auf Nachfrage (teils gegen Aufpreis) eine eigene IPv4 oder schalten von DS-Lite auf „Dual Stack“ um. Das ist die Alternative zum Tunnel.

## Was du brauchst {#voraussetzungen}

- Ein **kostenloses Cloudflare-Konto**.
- Deine **Domain bei Cloudflare**: Die Nameserver der Domain zeigen auf Cloudflare (das stellst du beim Registrar ein; Cloudflare führt dich beim Hinzufügen der Domain durch).
- Den **Proxy** auf dem Host. Richtest du einen Tunnel ein, startet CON10ER den Proxy bei Bedarf selbst.
- Ausgehend muss der Host Cloudflare erreichen: **Port 7844** (UDP für QUIC, sonst TCP) und HTTPS (443). Das ist bei Heimanschlüssen normalerweise offen.

## Zwei Wege zur Einrichtung {#wege}

| | Tunnel-Token aus dem Dashboard | Automatisch mit API-Token |
|---|---|---|
| Was du bei Cloudflare tust | Tunnel anlegen, öffentliche Hostnamen eintragen | Ein API-Token mit drei Rechten erstellen |
| Was CON10ER tut | cloudflared starten und überwachen | zusätzlich Tunnel, Hostnamen und DNS-Einträge anlegen und nachziehen |
| Neue Domain auf dem Host | Hostnamen im Dashboard ergänzen | passiert von selbst |
| Rechte, die CON10ER bekommt | nur dieser eine Tunnel | Tunnel und DNS der freigegebenen Zonen |

Beide Wege sind gleich sicher betrieben: Die Tokens speichert CON10ER **verschlüsselt** und zeigt sie nie wieder an, auch nicht dem Assistenten. Empfohlen für den Einstieg ist das Tunnel-Token.

## Schritt für Schritt: mit Tunnel-Token {#token}

1. Öffne in CON10ER **Domains → Proxy** und klicke in der Karte **Tunnel** auf **Tunnel einrichten**. Wähle den Host und den Weg **Tunnel-Token aus dem Cloudflare-Dashboard**.
2. Öffne das [Cloudflare-Dashboard (Zero Trust)](https://one.dash.cloudflare.com/), dann **Networks → Tunnels**, und klicke auf **Create a tunnel**.
3. Wähle **Cloudflared** und gib einen Namen ein, zum Beispiel `con10er-nas-keller`. CON10ER schlägt dir einen vor, den du kopieren kannst.
4. Bei **Install and run a connector** zeigt Cloudflare einen Befehl wie `cloudflared service install eyJhIjoi…`. Kopiere ihn. **Ausführen musst du ihn nicht** – cloudflared startet CON10ER.
5. Lege unter **Public Hostnames** für jede Domain des Hosts einen Eintrag an:
   - **Subdomain** und **Domain**: zum Beispiel `cloud` und `example.de`
   - **Service Type**: `HTTP`
   - **URL**: `con10er-proxy:8880`

   Cloudflare legt dabei den DNS-Eintrag (CNAME) selbst an. Die Liste der Hostnamen zeigt dir der Assistent-Dialog zum Kopieren.
6. Zurück in CON10ER: Füge den kopierten Befehl (oder nur das Token) ein und klicke auf **Speichern und verbinden**.
7. Im letzten Schritt siehst du live, wie cloudflared startet, sich mit Cloudflare verbindet (normal sind **vier Verbindungen** zu zwei Rechenzentren in deiner Nähe, etwa `fra06` und `ams02`) und welche Hostnamen durch den Tunnel gehen.

**Tipp für viele Subdomains:** Ein einziger öffentlicher Hostname `*.example.de` mit derselben URL deckt alle Subdomains ab; der Proxy verteilt nach Hostnamen. Den DNS-Eintrag dafür legt Cloudflare nicht selbst an: Setze einen CNAME `*` auf `<Tunnel-ID>.cfargotunnel.com` (die Adresse steht im Status unter **CNAME-Ziel**). Das kostenlose Zertifikat von Cloudflare deckt nur eine Ebene ab (`app.example.de`, nicht `a.app.example.de`).

## Schritt für Schritt: automatisch mit API-Token {#api}

1. Wähle im Dialog den Weg **Automatisch mit Cloudflare-API-Token**.
2. Öffne bei Cloudflare [My Profile → API Tokens](https://dash.cloudflare.com/profile/api-tokens), klicke auf **Create Token** und bei **Custom token** auf **Get started**.
3. Vergib genau diese Berechtigungen:
   - `Account · Cloudflare Tunnel · Edit`
   - `Zone · DNS · Edit`
   - `Zone · Zone · Read`

   Unter **Zone Resources** wählst du **Include → Specific zone** und deine Domain(s).
4. Erstelle das Token und kopiere es (Cloudflare zeigt es nur einmal).
5. Trage es in CON10ER ein. Die **Konto-ID** brauchst du nur, wenn das Token mehrere Konten sieht. Der **Name des Tunnels** ist frei wählbar (Standard `con10er-<host>`).
6. CON10ER legt den Tunnel an, setzt für jede HTTP-Domain des Hosts einen öffentlichen Hostnamen auf den Proxy und einen CNAME über Cloudflare (orange Wolke) und startet cloudflared. Legst du später neue Domains an, zieht CON10ER Tunnel und DNS nach; entfernte Domains verlieren ihren Eintrag wieder.

CON10ER ändert **nur DNS-Einträge, die es selbst angelegt hat**. Gibt es für einen Namen schon einen Eintrag (etwa einen alten A-Eintrag auf deine frühere IP), bleibt er stehen; der Status zeigt dann ein Problem. Lösche den alten Eintrag bei Cloudflare, dann legt CON10ER den CNAME beim nächsten Abgleich an.

Beim **Entfernen** des Tunnels kannst du wählen, ob CON10ER auch bei Cloudflare aufräumt: seine DNS-Einträge und den Tunnel löschen.

## Zertifikate hinter dem Tunnel {#zertifikate}

Mit dem Tunnel **endet TLS bei Cloudflare**: Besucher sehen das Zertifikat von Cloudflare, das Cloudflare selbst ausstellt und erneuert. Die Strecke von Cloudflare zu deinem Host ist durch den Tunnel verschlüsselt. Auf dem Host brauchst du dafür **kein eigenes Zertifikat** und kein Origin-Zertifikat.

Daraus folgt für Let’s Encrypt:

- **HTTP-01 geht hinter dem Tunnel nicht.** Let’s Encrypt müsste deinen Host über Port 80 erreichen; die Anfrage landet aber bei Cloudflare. CON10ER fragt deshalb für Domains auf Hosts mit Tunnel **keine** HTTP-01-Zertifikate mehr an, statt immer wieder Fehler zu sammeln. In der Domain-Liste steht bei diesen Domains **TLS bei Cloudflare**.
- **DNS-01 geht weiterhin.** Hast du unter **DNS & Zertifikate** einen DNS-Anbieter für die Zone hinterlegt (bei Cloudflare reicht ein Token mit `Zone · DNS · Edit`), holt der Proxy echte Zertifikate. Das ist nur nützlich, wenn du im **LAN** direkt per HTTPS auf den Host zugreifst, etwa über einen lokalen DNS-Eintrag.
- Für den Weg über den Tunnel nimmt der Proxy einen eigenen Eingang (`tunnel`, Port 8880), der nur im Netz `con10er-tunnel` erreichbar ist und nie auf dem Host veröffentlicht wird. Dort gibt es keine Umleitung auf HTTPS – die hat Cloudflare schon erledigt. HSTS, Sicherheits-Header, Basic Auth und Upload-Grenze gelten wie gewohnt; **IP-Freigaben** prüfen die Adresse des Besuchers, die Cloudflare mitschickt.

## Was nicht durch den Tunnel geht {#grenzen}

- **TCP-Routen** (etwa SSH auf Port 2222 oder eine Datenbank) gehen nicht durch den Tunnel. Cloudflare leitet über einen Tunnel nur HTTP(S) an Besucher ohne eigene Software weiter. Für Admin-Zugriffe nimm ein VPN (z. B. WireGuard über IPv6) oder Cloudflare Access mit cloudflared auf deinem Rechner.
- **Große Uploads:** Cloudflare begrenzt Anfragen im kostenlosen Tarif auf 100 MB. Für Nextcloud & Co. stelle in der Anwendung kleinere Teile („chunked upload“) ein.
- Der Datenverkehr läuft über Cloudflare. Cloudflare sieht die Inhalte, weil TLS dort endet. Für sehr vertrauliche Dienste ist ein VPN die bessere Wahl.

## Status lesen {#status}

Die Karte **Tunnel** auf **Domains → Proxy** zeigt für jeden Host mit Tunnel:

| Anzeige | Bedeutung |
|---|---|
| **Verbunden** | cloudflared hat mindestens eine Verbindung zu Cloudflare |
| **Verbindet** | cloudflared läuft, hat aber noch keine Verbindung (siehe Fehlersuche) |
| **Startet** | CON10ER lädt das Image oder legt den Container an |
| **Fehler** | cloudflared startet nicht oder Cloudflare lehnt ab; die Meldung steht darunter |
| **Aus** | Tunnel ausgeschaltet; Tokens bleiben gespeichert |

Bei den Hostnamen heißt **Über den Tunnel**, dass Cloudflare die Domain an den Proxy schickt. **Fehlt im Tunnel** bedeutet: Im Dashboard fehlt der öffentliche Hostname. **Zeigt woanders hin**: Der Hostname im Dashboard hat eine andere URL als `con10er-proxy:8880`. **Noch unbekannt**: cloudflared hat noch keine Konfiguration von Cloudflare bekommen.

Mit dem Schalter in der Karte schaltest du einen Tunnel aus und wieder ein. Aus heißt: Die Domains des Hosts sind von außen nicht mehr erreichbar.

## Fehlersuche {#fehlersuche}

**„Provided Tunnel token is not valid“** – Das Token ist unvollständig. Kopiere den Befehl aus dem Dashboard noch einmal vollständig (das Token ist sehr lang) und trage ihn neu ein.

**Bleibt auf „Verbindet“, Meldung mit `edge discovery` oder `DNS query failed`** – Der Host kann die Adressen von Cloudflare nicht auflösen. Prüfe den DNS-Server des Hosts bzw. von Docker (`/etc/resolv.conf`), etwa mit `nslookup region1.v2.argotunnel.com`.

**Bleibt auf „Verbindet“, Meldung mit `timeout` oder `failed to dial`** – Ausgehend ist Port 7844 gesperrt. Gib ihn in der Firewall frei (UDP und TCP). cloudflared versucht von selbst TCP, wenn QUIC nicht geht.

**„Unauthorized“ oder „Invalid tunnel secret“** – Das Token gehört zu einem Tunnel, der gelöscht wurde oder dessen Token erneuert wurde. Hole im Dashboard das aktuelle Token und trage es neu ein.

**Hostname „Fehlt im Tunnel“** – Lege im Dashboard beim Tunnel unter **Public Hostnames** einen Eintrag mit URL `con10er-proxy:8880` an. Die Anzeige aktualisiert sich nach wenigen Sekunden.

**Die Seite zeigt Fehler 502 oder 1033 von Cloudflare** – 1033 heißt: Kein cloudflared ist verbunden; prüfe die Karte. 502 heißt: Cloudflare erreicht den Proxy nicht. Steht die URL wirklich auf `con10er-proxy:8880` (nicht 80 oder 443)? Läuft der Proxy?

**Die Seite zeigt 404 vom Proxy** – Für den Hostnamen gibt es auf diesem Host keine Route. Lege sie unter **Domains** an.

**Endlose Umleitungen (ERR_TOO_MANY_REDIRECTS)** – Der öffentliche Hostname zeigt auf `https://con10er-proxy:443` oder `http://con10er-proxy:80`. Dort leitet der Proxy auf HTTPS um. Stelle die URL auf `HTTP` und `con10er-proxy:8880`.

**API-Weg: „Dem API-Token fehlt eine Berechtigung“** – Ergänze die Rechte aus dem Abschnitt oben und vergiss nicht die Zone unter **Zone Resources**.

**API-Weg: „Die Zone liegt nicht in diesem Cloudflare-Konto“** – Die Domain ist nicht (oder in einem anderen Konto) bei Cloudflare. Füge sie dort hinzu oder setze den CNAME bei deinem DNS-Anbieter selbst auf das **CNAME-Ziel**.

## Mit dem Assistenten {#assistent}

Der Assistent kann den Tunnel für dich einrichten, im Chat ebenso wie über MCP und die REST-API. Er liest den Status (`tunnel_status`), plant das Einrichten (`tunnel_configure`) und das Ein- und Ausschalten (`tunnel_set_enabled`) als Pläne mit Freigabe. Das **Token trägst du selbst ein**: Der Plan enthält dafür einen DU-Schritt, und der Assistent sieht den Wert nie.
