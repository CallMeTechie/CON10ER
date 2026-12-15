---
title: Zertifikate durch GateControl
summary: Jede Domain bekommt automatisch ein HTTPS-Zertifikat. GateControl holt es bei Let’s Encrypt per HTTP-01, eines pro Hostname; CON10ER zeigt Status und Ablauf.
order: 20
related: [domains/proxy, domains/probleme]
open_in: /domains/dns
open_in_label: DNS & Zertifikate
keywords: [zertifikat, let's encrypt, acme, http-01, staging, erneuerung, ablauf, gatecontrol]
updated: 0.3.0
questions: Woher kommen die HTTPS-Zertifikate? | Gibt es Wildcard-Zertifikate? | Was tun, wenn ein Zertifikat nicht kommt?
---

## Wie Zertifikate entstehen {#wie}

Sobald eine Route in GateControl angelegt ist, holt **GateControl** das Zertifikat für ihren Hostnamen bei Let’s Encrypt, per **HTTP-01**, und erneuert es rechtzeitig. Voraussetzung: Der DNS-Eintrag des Hostnamens zeigt auf die öffentliche IP von GateControl. Wildcard-Zertifikate und DNS-01 gibt es für Routen nicht. [In CON10ER öffnen: DNS & Zertifikate](app:/domains/dns)

## Status in CON10ER {#status}

CON10ER liest den Stand der Zertifikate regelmäßig aus GateControl: **gültig**, **wird ausgestellt**, **läuft ab** (weniger als 20 Tage) oder **fehlgeschlagen** mit der Meldung von GateControl. Läuft ein Zertifikat bald ab oder schlägt es fehl, schickt CON10ER eine Benachrichtigung.

## Erneut anfordern {#erneuern}

Hast du die Ursache eines Fehlers behoben (meist DNS), klicke bei dem Zertifikat auf **Neu ausstellen**. CON10ER bittet GateControl, es sofort erneut zu versuchen. Let’s Encrypt begrenzt die Zahl der Versuche; probiere es nicht ständig.

## ACME-Konto {#konto}

E-Mail-Adresse und Staging-Umgebung des ACME-Kontos stellst du in GateControl ein. CON10ER zeigt sie nur an.
