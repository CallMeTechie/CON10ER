---
title: Zertifikate mit Let’s Encrypt
summary: Jede Domain bekommt automatisch ein HTTPS-Zertifikat. HTTP-01 reicht für die meisten Fälle, DNS-01 braucht es für Wildcards und Hosts ohne offenen Port 80.
order: 20
related: [domains/proxy, domains/probleme]
open_in: /domains/dns
open_in_label: DNS & Zertifikate
keywords: [zertifikat, let's encrypt, acme, http-01, dns-01, wildcard, staging, erneuerung, ablauf, cloudflare, hetzner, inwx, ionos, desec, rfc2136, api-token]
updated: 0.3.0
questions: Woher kommen die HTTPS-Zertifikate? | Was ist der Unterschied zwischen HTTP-01 und DNS-01? | Wie bekomme ich ein Wildcard-Zertifikat?
---

## Wie Zertifikate entstehen {#ablauf}

Sobald eine Domain angelegt ist, fragt der Proxy bei **Let’s Encrypt** ein Zertifikat an. Let’s Encrypt prüft vorher, ob die Domain wirklich dir gehört. Dafür gibt es zwei Wege, die **Challenges**. Das Zertifikat gilt 90 Tage; der Proxy erneuert es **30 Tage vor Ablauf** von selbst.

Einstellungen dazu findest du unter **Domains → DNS & Zertifikate** im Kasten **Let’s Encrypt (ACME)**. [In CON10ER öffnen: DNS & Zertifikate](app:/domains/dns)

- **E-Mail:** Let’s Encrypt schreibt dorthin, falls ein Zertifikat bald abläuft. Optional, aber empfohlen.
- **Standard-Challenge:** HTTP-01 oder DNS-01, siehe unten.
- **Staging-Umgebung:** zum Ausprobieren. Die Zertifikate sind dann nicht vertrauenswürdig, aber du stößt nicht an die Grenzen von Let’s Encrypt.

## HTTP-01: der einfache Weg {#http-01}

Let’s Encrypt ruft eine Datei unter `http://deine-domain/.well-known/acme-challenge/…` ab, die der Proxy bereithält.

Voraussetzungen:

- Der DNS-Eintrag der Domain zeigt auf diesen Host.
- **Port 80 ist von außen erreichbar.** Auch wenn alle Besucher HTTPS nutzen: Ohne Port 80 klappt HTTP-01 nicht. Prüfe Firewall und Router.

Wildcard-Zertifikate wie `*.example.de` gehen mit HTTP-01 nicht.

## DNS-01: Wildcards und geschlossene Ports {#dns-01}

Hier legt der Proxy für die Prüfung kurz einen TXT-Eintrag `_acme-challenge.deine-domain` im DNS an. Dafür braucht er Zugang zu deinem DNS:

- über die **API deines DNS-Anbieters**: Cloudflare, Hetzner, INWX, IONOS oder deSEC, mit einem API-Token;
- oder über **RFC 2136** (dynamische DNS-Updates mit TSIG-Schlüssel) an den eingebauten DNS-Server von CON10ER.

Beides richtest du als **Zone** ein:

1. Öffne **DNS & Zertifikate** und klicke **Zone einrichten (geführt)**.
2. **Wildcard beim DNS-Anbieter:** Wähle den Anbieter, gib das API-Token ein und lass **Zertifikate per DNS-01 über die API** eingeschaltet. CON10ER speichert das Token verschlüsselt und zeigt es nie wieder an. Siehe [Wildcard beim Anbieter](hb:dns/wildcard).
3. **CON10ER als DNS-Server:** Hier braucht es kein Token, der Proxy schreibt die Prüfeinträge mit dem TSIG-Schlüssel der Zone direkt in den eingebauten DNS-Server. Siehe [CON10ER als DNS-Server](hb:dns/dns-server#dns-01).
4. Wähle für einzelne Domains **DNS-01** oder stelle die **Standard-Challenge** auf DNS-01.

Die Zone gilt auch für alle Subdomains. Für andere Anbieter oder einen fremden RFC-2136-Server legst du den Zugang über die API (`PUT /proxy/dns-providers`) oder den KI-Assistenten an.

Pro Host kann der Proxy je Anbieter nur **einen** Zugang nutzen. Hast du zwei Zonen beim selben Anbieter mit verschiedenen Tokens, nimm ein Token, das beide Zonen darf.

## Wildcard-Zertifikate {#wildcard}

Ein Wildcard-Zertifikat wie `*.shop.example.de` deckt alle Namen eine Ebene darunter ab: `api.shop.example.de`, `admin.shop.example.de` und so weiter. Das spart Anfragen bei Let’s Encrypt und verrät keine Hostnamen in öffentlichen Zertifikatslisten.

Trage beim Anlegen einer Domain unter **Wildcard-Zertifikat** zum Beispiel `*.shop.example.de` ein und wähle **DNS-01**. Weitere Domains darunter nutzen dasselbe Zertifikat automatisch.

## Status, Warnungen und neu ausstellen {#status}

In der **Übersicht** zeigt die Spalte **Zertifikat** für jede Domain:

- **gültig** mit dem Ablaufdatum oder „Wildcard“;
- **läuft ab in … Tagen**, wenn die Erneuerung bisher nicht geklappt hat;
- **fehlgeschlagen** mit der Fehlermeldung von Let’s Encrypt;
- **fehlt**, solange das Zertifikat angefordert wird.

Schlägt eine Ausstellung fehl oder läuft ein Zertifikat bald ab, schickt CON10ER eine **Benachrichtigung** (Ereignisse `certificate.failed` und `certificate.expiring`), wenn du dafür eine Regel hast.

Mit **Neu ausstellen** in der Liste der Zertifikate verwirft der Proxy ein Zertifikat und holt sofort ein neues. Er startet dafür kurz neu. Nutze das sparsam: Let’s Encrypt erlaubt nur wenige gleiche Zertifikate pro Woche.
