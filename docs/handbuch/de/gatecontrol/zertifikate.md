---
title: Zertifikate durch GateControl
summary: Jede Domain bekommt automatisch ein HTTPS-Zertifikat. GateControl holt es bei Let’s Encrypt per HTTP-01, eines pro Hostname, und erneuert es. CON10ER zeigt Status und Ablauf.
order: 40
related: [gatecontrol/anbinden, gatecontrol/probleme, dns/weg-waehlen]
open_in: /domains/dns
open_in_label: DNS & Zertifikate
keywords: [zertifikat, let's encrypt, acme, http-01, staging, erneuerung, ablauf, gatecontrol, wildcard, dns-01, tls, https]
updated: 0.3.0
questions: Woher kommen die HTTPS-Zertifikate? | Gibt es Wildcard-Zertifikate? | Was tun, wenn ein Zertifikat nicht kommt? | Wo stelle ich das ACME-Konto ein?
---

## Wie Zertifikate entstehen {#wie}

Sobald eine Route in GateControl angelegt ist, holt **GateControl** das Zertifikat für ihren Hostnamen bei Let’s Encrypt und erneuert es rechtzeitig. Es nutzt dafür **HTTP-01**: Let’s Encrypt ruft eine Prüfadresse über Port 80 bei GateControl ab.

Damit das klappt, muss der DNS-Eintrag des Hostnamens auf die öffentliche IP von **GateControl** zeigen, nicht auf den Host mit dem Container. [In CON10ER öffnen: DNS & Zertifikate](app:/domains/dns)

Deine Hosts brauchen kein Zertifikat und keinen offenen Port 80. Das gilt auch für Heimserver im Modus Tunnel.

## Ein Zertifikat pro Hostname {#pro-hostname}

Jeder Hostname bekommt sein eigenes Zertifikat, zum Beispiel `shop.example.de` und `admin.shop.example.de`. Ein **Wildcard-Zertifikat** (`*.shop.example.de`) gibt es nicht, und **DNS-01** braucht es deshalb auch nicht. Ein API-Token beim DNS-Anbieter dient nur dazu, die DNS-Einträge zu setzen und zu prüfen.

Ein Wildcard-**Eintrag** im DNS ist trotzdem praktisch: Er sorgt dafür, dass neue Subdomains sofort auf GateControl zeigen. Die Zertifikate holt GateControl dann einzeln.

TCP-Routen bekommen ein Zertifikat nur, wenn du **TLS durch GateControl** einschaltest (siehe [Domains von Hand](hb:domains/routen#tcp)). Sonst leitet GateControl TCP unverändert weiter.

## Status in CON10ER {#status}

CON10ER liest den Stand der Zertifikate regelmäßig aus GateControl:

- **gültig**, mit Ablaufdatum („GateControl · bis 12.03.2027“),
- **wird ausgestellt**, solange GateControl noch prüft,
- **läuft ab**, wenn weniger als 20 Tage übrig sind,
- **fehlgeschlagen**, mit der Meldung von GateControl.

Läuft ein Zertifikat bald ab oder schlägt es fehl, schickt CON10ER eine Benachrichtigung. Die Karte **Zertifikate** unter **Domains › DNS & Zertifikate** zeigt das ACME-Konto, die Zahl der Zertifikate, die nächste Erneuerung und Probleme. Sie dient nur zur Anzeige; ändern kannst du es in GateControl.

## Erneut versuchen {#erneuern}

Hast du die Ursache eines Fehlers behoben (meist DNS), öffne die Route unter **Domains** und klicke bei dem Zertifikat auf **Erneut versuchen**. CON10ER bittet GateControl, es sofort erneut zu probieren. Let’s Encrypt begrenzt die Zahl der Versuche; probiere es also nicht ständig.

## ACME-Konto {#konto}

E-Mail-Adresse und Umgebung des ACME-Kontos (**Produktion** oder **Staging** zum Testen) stellst du in GateControl ein. CON10ER zeigt sie nur an und verlinkt mit **In GateControl ändern** dorthin.
