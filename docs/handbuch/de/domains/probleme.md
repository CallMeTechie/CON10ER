---
title: Wenn etwas nicht klappt
summary: Ports 80 und 443 belegt, Zertifikat kommt nicht, Grenzen von Let’s Encrypt, Staging: die häufigsten Probleme mit Proxy und Zertifikaten und was hilft.
order: 40
related: [domains/proxy, domains/zertifikate]
open_in: /domains/proxy
open_in_label: Proxy
keywords: [fehler, port belegt, address already in use, zertifikat fehlt, rate limit, too many certificates, staging, 503, 404, 403, dns, firewall]
updated: 0.3.0
questions: Der Proxy startet nicht, Port belegt? | Warum bekomme ich kein Zertifikat? | Was tun bei too many certificates?
---

## Port 80 oder 443 ist belegt {#ports-belegt}

Die Karte des Hosts steht auf **Fehler** mit „ein Port ist auf dem Host schon belegt“. Meist läuft dort schon ein Webserver (nginx, Apache, ein anderer Proxy) oder ein Container mit Port 80.

- Finde heraus, wer den Port hat, zum Beispiel mit `ss -ltnp | grep ':80 '` auf dem Host.
- Beende den anderen Dienst oder verlege seine Domains in CON10ER.
- Oder gib dem Proxy unter **Ports ändern** andere Ports. Dann klappt HTTP-01 aber nur, wenn ein Router Port 80 von außen auf den neuen Port weiterleitet.

## Das Zertifikat kommt nicht {#zertifikat}

Steht ein Zertifikat auf **fehlt** oder **fehlgeschlagen**, lies die Meldung in der Spalte **Hinweis**. Häufige Ursachen:

- **DNS zeigt nicht auf den Host:** Prüfe mit `dig +short deine-domain`, ob die öffentliche IP des Hosts herauskommt. Neue Einträge brauchen manchmal einige Minuten.
- **Port 80 von außen nicht erreichbar** (bei HTTP-01): Firewall, Router oder Anbieter blockieren. Teste von einem anderen Netz aus `http://deine-domain/`.
- **Kein DNS-Anbieter für DNS-01:** Für Wildcards und DNS-01 muss unter **DNS & Zertifikate** eine Zone eingerichtet sein: beim Anbieter mit API-Token und eingeschaltetem DNS-01 oder mit CON10ER als DNS-Server.
- **Token ohne Rechte:** Das API-Token muss die Zone lesen und schreiben dürfen.
- **Host ohne öffentliche IPv4 (DS-Lite, CGNAT):** HTTP-01 kann den Host nicht erreichen. Richte einen [Tunnel](hb:domains/tunnel) ein; dann endet TLS bei Cloudflare und der Host braucht kein Zertifikat.

Hast du die Ursache behoben, klicke bei dem Zertifikat auf **Neu ausstellen**, oder warte: Der Proxy versucht es von selbst wieder.

## Grenzen von Let’s Encrypt {#rate-limits}

Let’s Encrypt begrenzt, wie viele Zertifikate du anfordern darfst, zum Beispiel höchstens 5 gleiche Zertifikate pro Woche und einige fehlgeschlagene Versuche pro Stunde. Die Meldung enthält dann `too many certificates` oder `rateLimited`.

- Warte, bis die Grenze abgelaufen ist (die Meldung nennt die Zeit).
- Nutze zum Ausprobieren die **Staging-Umgebung**.
- Fasse viele Subdomains mit einem **Wildcard-Zertifikat** zusammen.

## Staging-Zertifikate im Browser {#staging}

Mit **Staging-Umgebung** an zeigt der Browser eine Warnung, weil die Zertifikate nicht vertrauenswürdig sind. Das ist gewollt. Schalte Staging aus, wenn alles funktioniert; der Proxy holt dann echte Zertifikate.

## Die Seite zeigt 404, 403 oder 503 {#status-codes}

- **404:** Für diesen Hostnamen (oder Pfad) gibt es keine Domain auf diesem Host. Prüfe Schreibweise und Proxy-Host.
- **403:** Die IP-Freigabe der Domain lässt deine Adresse nicht zu. Im Zugriffslog steht „IP nicht freigegeben“.
- **503:** Der Ziel-Container läuft nicht oder heißt anders. Prüfe Projekt, Dienst und Port der Domain.
- **502:** Der Container antwortet nicht auf dem angegebenen Port, oder er spricht HTTPS: dann **Ziel spricht HTTPS** einschalten.
