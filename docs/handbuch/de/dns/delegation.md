---
title: Was ist DNS-Delegation?
summary: Wie Namen wie shop.example.de zu einer IP werden, was eine Zone ist und wie du einen Teil deiner Domain per NS-Eintrag an CON10ER abgibst.
order: 10
related: [dns/weg-waehlen, dns/dns-server, dns/probleme]
keywords: [dns, delegation, ns, nameserver, zone, subdomain, glue, ttl, resolver, autoritativ]
updated: 0.3.0
---

Damit jemand dein Projekt unter `shop.apps.example.de` erreicht, muss sein Rechner zuerst erfahren, welche IP-Adresse hinter dem Namen steht. Das erledigt das **DNS** (Domain Name System). Dieses Kapitel erklärt die Begriffe, die dir im Assistenten „DNS einrichten“ begegnen. Du musst nichts davon auswendig wissen, es hilft aber, wenn eine Prüfung einmal nicht grün wird.

## Wie ein Name aufgelöst wird {#namen}

Der Browser fragt nicht selbst bei allen Servern der Welt, sondern bei einem **Resolver**: meist der Router, der Provider oder ein öffentlicher Dienst wie `1.1.1.1` (Cloudflare), `8.8.8.8` (Google), `9.9.9.9` (Quad9) oder OpenDNS. Der Resolver arbeitet sich von oben nach unten durch:

1. Die **Root-Server** wissen, wer für `.de` zuständig ist.
2. Die Server von `.de` (bei der DENIC) wissen, welche **Nameserver** für `example.de` zuständig sind – das hast du beim Registrar festgelegt.
3. Diese Nameserver kennen die Einträge von `example.de`, etwa `www` oder `mail`.

Ein Nameserver, der für einen Namen die endgültige Antwort hat, heißt **autoritativ**. Der Resolver merkt sich jede Antwort für eine gewisse Zeit (siehe [TTL](#ttl)).

## Zonen und Delegation {#delegation}

Eine **Zone** ist der Teil des Namensraums, für den ein Satz Nameserver antwortet. `example.de` ist eine Zone. Darin kann der Inhaber einen Teil abgeben: Mit einem **NS-Eintrag** sagt die Zone `example.de` „für `apps.example.de` und alles darunter fragt bitte diese anderen Nameserver“. Das nennt man **Delegation**.

Genau das machst du, wenn CON10ER dein DNS-Server wird: Bei deinem bisherigen Anbieter trägst du in der Zone `example.de` ein, dass `apps.example.de` von `ns1.apps.example.de` beantwortet wird – und `ns1.apps.example.de` ist dein CON10ER-Server.

```text Beispiel in der Zone example.de
apps.example.de.      NS    ns1.apps.example.de.
ns1.apps.example.de.  A     203.0.113.10
```

## Warum eine Subdomain? {#subdomain}

Du kannst auch die ganze Domain an CON10ER geben, wir empfehlen aber eine **Subdomain** wie `apps`, `svc` oder `cloud`:

- Deine Website, E-Mail (MX-Einträge) und alles andere unter `example.de` bleiben beim bisherigen Anbieter und laufen weiter, egal was mit CON10ER passiert.
- Fällt der Server aus, betrifft es nur die Projektnamen unter `apps.example.de`.
- Für eine ganze Domain verlangen Registrierungsstellen wie die DENIC mindestens **zwei Nameserver** in verschiedenen Netzen. Bei einer Subdomain bist du frei; ein zweiter Nameserver ist trotzdem empfohlen, siehe [Zweiter Nameserver](hb:dns/zweiter-nameserver).

## Glue-Einträge {#glue}

Es gibt ein Henne-Ei-Problem: Der Nameserver `ns1.apps.example.de` liegt selbst in der Zone, die er beantworten soll. Ein Resolver kann ihn also nicht nach seiner eigenen Adresse fragen. Darum trägst du in der übergeordneten Zone zusätzlich die Adresse von `ns1.apps.example.de` ein (A für IPv4, AAAA für IPv6). Diese Adressen heißen **Glue**. Bei den meisten Anbietern sind das ganz normale A- und AAAA-Einträge; ein eigenes „Glue“-Feld brauchst du nur bei Nameservern der ganzen Domain beim Registrar.

## TTL und Caching {#ttl}

Jeder Eintrag hat eine **TTL** (Time to Live) in Sekunden. So lange darf ein Resolver eine Antwort behalten, ohne neu zu fragen. Auch „gibt es nicht“ wird zwischengespeichert, meist für die im SOA-Eintrag angegebene Zeit.

Das erklärt, warum neue Einträge nicht sofort überall sichtbar sind: Hat ein Resolver kurz vorher „gibt es nicht“ oder einen alten Wert gelernt, bleibt er dabei, bis die TTL abläuft. Die Live-Prüfung im Assistenten zeigt dir deshalb, welche Resolver den Eintrag schon sehen („sichtbar bei 3 von 5“) und **wann spätestens** alle ihn sehen. CON10ER setzt für seine eigenen Einträge kurze TTLs (300 Sekunden), damit Änderungen schnell ankommen.

> [!TIPP]
> Setze bei deinem Anbieter die TTL der neuen Einträge auf 300 Sekunden. Später kannst du sie erhöhen.
