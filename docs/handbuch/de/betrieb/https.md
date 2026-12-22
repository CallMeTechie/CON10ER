---
title: HTTPS
summary: Warum CON10ER HTTPS braucht und wie du es einrichtest – direkt im Server mit eigenem Zertifikat oder ACME, oder hinter einem Reverse-Proxy.
order: 40
related: [betrieb/reverse-proxy, zugriff/zwei-faktor, betrieb/haertung]
keywords: [https, tls, zertifikat, lets encrypt, acme, 8443, sicher, hsts, weiterleitung, port 80, eigenes zertifikat]
open_in: /settings/server/tls
open_in_label: Zertifikate & Zugang
updated: 0.2.0
---

Ohne HTTPS gehen Passwörter, Sitzungen und Tokens im Klartext übers Netz. Passkeys funktionieren nur über HTTPS mit einem Hostnamen.

## Über einen Reverse-Proxy {#proxy}

Ohne eigene TLS-Einstellung spricht CON10ER HTTP. Das Zertifikat holt ein Reverse-Proxy wie Caddy automatisch von Let’s Encrypt. Wie das geht, steht unter [Reverse-Proxy](hb:betrieb/reverse-proxy).

Sobald eine Anfrage über HTTPS kommt, setzt CON10ER selbst den Header `Strict-Transport-Security`. Setze dazu `CON10ER_COOKIE_SECURE=true`. Über HTTPS gehören die Anmelde-Cookies fest zu diesem Hostnamen (`__Host-`); eine Anmeldung über HTTP gilt dort nicht.

## Im Heimnetz {#heimnetz}

Auch im Heimnetz lohnt sich HTTPS, etwa mit einer eigenen Domain und DNS-Challenge oder einem internen Zertifikat. Ohne HTTPS funktionieren Passkeys nicht.

## Direkt im Server {#eingebaut}

CON10ER spricht HTTPS auch selbst, standardmäßig auf Port **8443**, und leitet HTTP weiter. Du richtest es unter **Einstellungen › Server › Zertifikate & Zugang** ein (Recht `settings:manage`). [In CON10ER öffnen: Zertifikate & Zugang](app:/settings/server/tls)

1. Wähle den **TLS-Modus**:
   - **ACME (Let’s Encrypt):** Trag die Domains und eine E-Mail-Adresse ein. Die Domains müssen per DNS auf den Server zeigen, und Port 80 muss von außen erreichbar sein (HTTP-01). **Erreichbarkeit von Port 80 prüfen** testet das vorher. CON10ER erneuert das Zertifikat 30 Tage vor Ablauf selbst; **Jetzt erneuern** holt sofort ein neues.
   - **Eigenes Zertifikat:** PEM-Dateien hochladen (der Schlüssel wird verschlüsselt gespeichert) oder Pfade auf dem Server angeben; geänderte Dateien übernimmt CON10ER ohne Neustart.
   - **Aus:** hinter einem Reverse-Proxy, der TLS beendet.
2. Lege unter **Ports und Weiterleitung** den HTTPS-Port und den HTTP-Port (für Weiterleitung und ACME) fest. **HTTP auf HTTPS umleiten** antwortet mit `308`.
3. Speichere. CON10ER startet nur die HTTPS-Listener neu; angemeldete Sitzungen bleiben. Lässt sich ein Port nicht öffnen, bleibt alles beim Alten.

> [!ACHTUNG]
> Schalte **HSTS senden** erst ein, wenn HTTPS dauerhaft funktioniert. Browser merken sich das ein Jahr lang.

Im Container veröffentlichst du die Ports, etwa `"443:8443"` und `"80:80"`. Agenten verbinden sich unabhängig davon immer verschlüsselt. Legst du die Einstellungen per Umgebungsvariable fest (`CON10ER_TLS_MODE` und weitere), zeigt die Seite sie nur an; siehe [Konfiguration](hb:betrieb/konfiguration).

Auch der KI-Assistent kann die Einstellungen ändern – als Plan mit hohem Risiko, der deine Freigabe braucht.
