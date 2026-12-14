---
title: Wildcard beim Anbieter
summary: Einen Wildcard-Eintrag bei Cloudflare, Hetzner, INWX, IONOS, deSEC, Strato oder einem anderen Anbieter setzen, das API-Token anlegen und live prüfen.
order: 30
related: [dns/weg-waehlen, dns/dyndns, dns/probleme]
open_in: /domains/dns/new?way=wildcard
open_in_label: DNS einrichten: Wildcard
keywords: [wildcard, stern, api token, cloudflare, hetzner, inwx, ionos, desec, strato, dns-01, a-record, aaaa]
updated: 0.3.0
---

Beim Wildcard-Weg bleibt deine Domain bei deinem DNS-Anbieter. Du setzt einmal `*.example.de` auf die IP deines Servers, und jedes Projekt unter `example.de` ist ohne weitere DNS-Arbeit erreichbar.

## Einrichten {#einrichten}

1. Öffne **Domains › DNS & Zertifikate** und klicke auf **Zone einrichten (geführt)**, dann **Zum Wildcard-Weg**. [In CON10ER öffnen: Wildcard einrichten](app:/domains/dns/new?way=wildcard)
2. Trag deine Domain ein, z. B. `example.de`. CON10ER schaut nach, welche Nameserver sie hat, und schlägt den Anbieter vor („Erkannt über die Nameserver von example.de“).
3. Wähle den **DNS-Anbieter**. Bei Cloudflare, Hetzner, INWX, IONOS und deSEC kann CON10ER Einträge über die API setzen; bei Strato und anderen trägst du sie selbst ein.
4. Hinterlege das **API-Token** (siehe unten) und klicke auf **Prüfen**.
5. Im Schritt **Wildcard-Eintrag prüfen** siehst du Soll und Ist. Klicke auf **Per API eintragen** oder trage die Einträge selbst ein: Name `*`, Typ `A` mit der IPv4 deines Servers und, falls vorhanden, Typ `AAAA` mit seiner IPv6, TTL 300.
6. Sobald die Einträge sichtbar sind, wird **Fertig** aktiv.

## API-Token {#token}

Das Token braucht CON10ER für drei Dinge: die Wildcard per API setzen, Zertifikate per DNS-01 (für Wildcard-Zertifikate wie `*.example.de`) und DynDNS. Es wird verschlüsselt gespeichert und nie wieder angezeigt. Gib dem Token so wenig Rechte wie möglich – nur die eine Zone, nur DNS.

### Cloudflare {#cloudflare}

Im Cloudflare-Dashboard: **Mein Profil › API-Tokens › Token erstellen**, Vorlage **DNS-Zone bearbeiten**. Unter **Zonenressourcen** nur die eine Zone auswählen. Den angezeigten Token kopierst du in CON10ER. Achte darauf, dass Einträge, die CON10ER prüft, auf **Nur DNS** (graue Wolke) stehen; über den Cloudflare-Proxy gerouteter Verkehr zeigt eine andere IP.

### Hetzner {#hetzner}

Hetzner verwaltet DNS-Zonen in der Hetzner Console. Lege im Projekt, in dem deine Zone liegt, unter **Sicherheit › API-Tokens** ein Token mit **Lesen & Schreiben** an. CON10ER nutzt die Hetzner-Cloud-API (`api.hetzner.cloud`) für Zonen und Records.

### INWX {#inwx}

INWX arbeitet mit Benutzername und Passwort. Lege im INWX-Konto am besten einen eigenen **API-Benutzer** ohne Zwei-Faktor-Anmeldung an, der nur DNS darf, und trage ihn in CON10ER als `benutzer:passwort` ein. Konten mit zweitem Faktor lehnt CON10ER mit einem Hinweis ab.

### IONOS {#ionos}

Im IONOS-Entwicklerportal einen **API-Schlüssel** erzeugen. Er besteht aus Präfix und Secret; in CON10ER trägst du beides als `präfix.secret` ein. Die Domain muss im selben Vertrag liegen.

### deSEC {#desec}

Bei deSEC unter **Token Management** ein Token anlegen, am besten auf die Domain beschränkt. deSEC akzeptiert keine TTL unter 3600 Sekunden; CON10ER setzt dort 3600.

### Strato {#strato}

Strato bietet keine API für DNS-Einträge. Trage den Wildcard-Eintrag im Kunden-Login unter **Domainverwaltung** selbst ein. CON10ER prüft trotzdem live, ob er ankommt. DynDNS und DNS-01 über die API gehen hier nicht.

### Andere Anbieter {#andere}

Jeder Anbieter, der A- und AAAA-Einträge mit `*` als Name erlaubt, funktioniert. Trag die Einträge in seiner Oberfläche ein; CON10ER prüft sie live.

## Live-Prüfung {#pruefen}

CON10ER fragt alle 15 Sekunden `1.1.1.1`, `8.8.8.8` und die Nameserver deiner Zone (ohne Zwischenspeicher) nach `*.example.de`. Zusätzlich fragt es einen zufälligen Namen wie `zufall-4c1e.example.de`: Löst der auf deine IP auf, greift die Wildcard wirklich. Die Spalte **Gefunden (live)** zeigt, was die Welt gerade sieht.

## Per API eintragen {#per-api}

**Per API eintragen** setzt die Wildcard-Einträge (A und AAAA) über das Token. Vorhandene Werte für denselben Namen ersetzt CON10ER; andere Einträge der Zone bleiben unberührt. Jede Änderung steht im Audit-Log. Auch der KI-Assistent kann das erledigen – als Plan, den du freigibst.

## Zertifikate per DNS-01 {#dns-01}

Für ein Wildcard-Zertifikat muss Let’s Encrypt sehen, dass dir die Domain gehört: CON10ER legt dafür kurz einen TXT-Eintrag `_acme-challenge` an (DNS-01). Das geht beim Wildcard-Weg nur mit API-Token. Einzelne Namen bekommen ihr Zertifikat auch per HTTP-01 ohne Token.
