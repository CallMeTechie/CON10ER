---
title: CON10ER selbst über den Proxy
summary: Die Oberfläche von CON10ER unter einer eigenen Domain mit gültigem Zertifikat, über denselben Proxy wie deine Projekte.
order: 30
related: [domains/proxy, domains/zertifikate, betrieb/https]
open_in: /domains
open_in_label: Domains
keywords: [con10er, oberfläche, ui, domain, https, eingebautes tls, reverse proxy, public url]
updated: 0.3.0
questions: Wie erreiche ich CON10ER unter einer eigenen Domain? | Brauche ich dann noch HTTPS im Server?
---

## Einrichten {#einrichten}

Auch CON10ER selbst kann der Proxy ausliefern, etwa unter `con10er.example.de`:

1. Lege eine Domain an, wähle als Proxy-Host den Host, auf dem CON10ER läuft (meist **lokal**).
2. Wähle als Ziel **CON10ER-Oberfläche**.
3. Setze `CON10ER_PUBLIC_URL` auf die neue Adresse, zum Beispiel `https://con10er.example.de`, und starte den Server neu. Agenten und Links in Benachrichtigungen nutzen diese Adresse.

CON10ER findet selbst heraus, wie der Proxy den Server erreicht: Läuft CON10ER als Container, tritt der Proxy seinem Netzwerk bei. Läuft es direkt auf dem Host, geht der Weg über `host.docker.internal`; dann muss der Server auf einer Adresse lauschen, die aus Containern erreichbar ist (nicht nur `127.0.0.1`). Passt das nicht, setze `CON10ER_PROXY_UI_UPSTREAM` auf `host:port`.

Die Oberfläche kann nur der Proxy auf dem Host von CON10ER ausliefern, außer du setzt `CON10ER_PROXY_UI_UPSTREAM`.

## Und HTTPS im Server? {#https-im-server}

CON10ER kann HTTPS auch selbst (siehe [HTTPS](hb:betrieb/https#eingebaut)). Beides gleichzeitig ist nicht sinnvoll: Beide wollen Port 80 für Let’s Encrypt, und du hättest zwei Zertifikate für dieselbe Domain.

Liefert der Proxy die Oberfläche aus, **schalte HTTPS im Server aus** (Einstellungen → HTTPS). Die Karte des Hosts unter **Proxy** zeigt einen Hinweis, solange beides an ist. Der Proxy spricht mit CON10ER intern über HTTP; nach außen ist alles HTTPS.

Trage außerdem das Netz des Proxys in `CON10ER_TRUSTED_PROXIES` ein, damit CON10ER die echte IP der Besucher sieht (Audit-Log, Sperre nach Fehlversuchen).
