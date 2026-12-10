---
title: HTTPS
summary: Warum CON10ER HTTPS braucht und wie du es heute mit einem Reverse-Proxy einrichtest. HTTPS direkt im Server kommt mit Version 0.2.0.
order: 40
related: [betrieb/reverse-proxy, zugriff/zwei-faktor, betrieb/haertung]
keywords: [https, tls, zertifikat, lets encrypt, acme, 8443, sicher]
updated: 0.2.0
---

Ohne HTTPS gehen Passwörter, Sitzungen und Tokens im Klartext übers Netz. Passkeys funktionieren nur über HTTPS mit einem Hostnamen.

## Heute: über den Reverse-Proxy {#proxy}

CON10ER spricht selbst HTTP. Das Zertifikat holt ein Reverse-Proxy wie Caddy automatisch von Let’s Encrypt. Wie das geht, steht unter [Reverse-Proxy](hb:betrieb/reverse-proxy).

Sobald eine Anfrage über HTTPS kommt, setzt CON10ER selbst den Header `Strict-Transport-Security`. Setze dazu `CON10ER_COOKIE_SECURE=true`.

## Im Heimnetz {#heimnetz}

Auch im Heimnetz lohnt sich HTTPS, etwa mit einer eigenen Domain und DNS-Challenge oder einem internen Zertifikat. Ohne HTTPS funktionieren Passkeys nicht.

## Demnächst: direkt im Server {#eingebaut}

Mit Version 0.2.0 kann der Server HTTPS selbst sprechen, mit eigenem Zertifikat oder automatisch per ACME, und HTTP weiterleiten. Dieser Abschnitt wird dann ergänzt.
