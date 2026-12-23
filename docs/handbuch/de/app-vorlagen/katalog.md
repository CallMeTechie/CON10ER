---
title: Der App-Katalog
summary: Fertige Stacks aus Vorlagen – Nextcloud, Gitea, Vaultwarden, Paperless-ngx und mehr. Was im offiziellen Katalog steckt, was „signiert“ bedeutet und woher die Images kommen.
order: 10
runtimes: [docker]
related: [app-vorlagen/installieren, app-vorlagen/eigene-kataloge, vorlagen-schreiben/format]
open_in: /apps
open_in_label: Apps
keywords: [apps, app-katalog, vorlage, template, nextcloud, gitea, vaultwarden, paperless, immich, wordpress, signiert, katalog]
updated: 0.11.0
questions: Welche Apps kann ich mit einem Klick installieren? | Was bedeutet „signiert“ beim Katalog?
---

Unter **Apps** findest du fertige Stacks: Vorlagen, aus denen CON10ER mit wenigen Angaben einen normalen Compose-Stack macht. Du füllst ein Formular aus, siehst die Vorschau und installierst. Danach ist die App ein Stack wie jeder andere – mit Revisionen, Secrets, Domain und Backup.

## Die Apps nutzen offizielle Images {#images}

CON10ER liefert keine Fremdsoftware mit. Jede Vorlage nutzt das **offizielle Image** des Herstellers, immer mit festem Tag (nie `latest`). Einzige Ausnahme ist BookStack: Das Projekt bietet kein eigenes Image und verweist in seiner Dokumentation auf das Image von LinuxServer.io, das die Vorlage nutzt. Das Image der [Dev-Box](hb:app-vorlagen/dev-box) baut das CON10ER-Projekt selbst. Erst wenn du installierst, lädt der Host das Image aus der Registry des Herstellers. Du entscheidest also bewusst, welche Software läuft.

## Der offizielle Katalog {#offiziell}

Der offizielle Katalog ist Teil von CON10ER. Er enthält 42 Apps:

| App | Kategorie | Wofür |
|---|---|---|
| Nextcloud | Produktivität | Dateien, Kalender und Kontakte (mit PostgreSQL und Redis) |
| Gitea | Entwicklung | Git-Server mit Weboberfläche (mit PostgreSQL) |
| Vaultwarden | Sicherheit | Passwort-Manager für die Bitwarden-Apps |
| Paperless-ngx | Produktivität | Dokumente scannen und durchsuchen (mit PostgreSQL und Valkey) |
| Immich | Medien | Fotos und Videos |
| Uptime Kuma | Betrieb | Uptime-Statusseite und Prüfungen |
| PostgreSQL | Datenbanken | Eigene Datenbank für andere Anwendungen |
| Redis | Datenbanken | Cache und Warteschlange |
| Mosquitto | Smart Home | MQTT-Broker mit Benutzer und Passwort |
| Home Assistant | Smart Home | Hausautomation |
| Jellyfin | Medien | Medienserver |
| WordPress | Web | Website und Blog (mit MariaDB) |
| Stirling-PDF | Produktivität | PDFs bearbeiten, umwandeln und zusammenführen |
| BookStack | Produktivität | Wiki in Büchern (mit MariaDB; Image von LinuxServer.io, siehe unten) |
| Vikunja | Produktivität | Aufgaben und Kanban (mit PostgreSQL) |
| Joplin Server | Produktivität | Synchronisation für Joplin-Notizen (mit PostgreSQL) |
| Mealie | Produktivität | Rezepte, Wochenplan, Einkaufsliste |
| FreshRSS | Produktivität | Feed-Reader für RSS und Atom |
| Matrix Synapse | Kommunikation | Matrix-Server (mit PostgreSQL, optional Element Web) |
| Mattermost | Kommunikation | Team-Chat (mit PostgreSQL) |
| Rocket.Chat | Kommunikation | Chat für Teams und Communitys (mit MongoDB) |
| Forgejo | Entwicklung | Git-Server (mit PostgreSQL) |
| Woodpecker CI | Entwicklung | CI/CD für Gitea, Forgejo und GitHub |
| Docker Registry | Entwicklung | Eigene Registry mit Anmeldung |
| n8n | Entwicklung | Workflows und Automatisierung |
| Grafana | Betrieb | Dashboards und Alarme |
| Prometheus | Betrieb | Metriken sammeln und abfragen |
| Loki | Betrieb | Logs sammeln und durchsuchen |
| Dozzle | Betrieb | Container-Logs live im Browser |
| Homepage | Betrieb | Startseite für deine Dienste |
| Navidrome | Medien | Musik-Streaming |
| Audiobookshelf | Medien | Hörbücher und Podcasts |
| AdGuard Home | Sicherheit | DNS-Werbeblocker (Port 53, siehe [besondere Anforderungen](hb:app-vorlagen/besondere-anforderungen#port-53)) |
| Pi-hole | Sicherheit | DNS-Werbeblocker (Port 53) |
| WireGuard (wg-easy) | Sicherheit | VPN mit Weboberfläche (UDP-Port, siehe [WireGuard](hb:app-vorlagen/besondere-anforderungen#wireguard)) |
| authentik | Sicherheit | Single Sign-on (mit PostgreSQL) |
| Node-RED | Smart Home | Abläufe für Smart Home und IoT |
| Zigbee2MQTT | Smart Home | Zigbee-Geräte per MQTT (USB-Adapter, siehe [USB-Geräte](hb:app-vorlagen/besondere-anforderungen#usb)) |
| Ghost | Web | Blog und Newsletter (mit MySQL) |
| MariaDB | Datenbanken | MySQL-kompatible Datenbank |
| DispliX | Produktivität | Digital Signage, Türschilder und Bildschirm teilen (mit PostgreSQL; kommerziell, braucht einen Lizenzschlüssel, siehe [DispliX](hb:app-vorlagen/besondere-anforderungen#displix)) |
| Dev-Box (Debian) | Entwicklung | Debian fürs Terminal, vorbereitet für Claude Code, mit GateControl-Agent (siehe [Dev-Box](hb:app-vorlagen/dev-box)) |

Die Kachel zeigt das Logo der App (sonst ihr Kürzel), ihre Version und wie oft sie in deinem Mandanten installiert ist. Die Logos sind Teil des signierten Katalogs und stammen aus den offiziellen Quellen der Projekte. Apps mit besonderen Anforderungen – UDP-Ports, Port 53, USB-Geräte, Host-Netz – zeigen auf der Installationsseite einen Hinweis; mehr unter [Apps mit besonderen Anforderungen](hb:app-vorlagen/besondere-anforderungen).

## Apps in der CON10ER Cloud {#cloud}

Als Kunde der **CON10ER Cloud** installierst du 28 der 42 Apps direkt dort. Paperless-ngx, Immich und Audiobookshelf legen ihre Dateien dann in Volumes ab, und du lädst Dokumente, Fotos und Hörbücher im Browser hoch. DispliX läuft dort ohne DispliX Share, weil das Relay eigene Ports braucht.

Diese Apps laufen **nur auf eigenen Hosts**:

| Apps | Warum |
|---|---|
| Jellyfin, Navidrome | lesen Filme oder Musik aus einem Ordner auf dem Host |
| AdGuard Home, Pi-hole, WireGuard, Mosquitto | brauchen einen eigenen Port; in der CON10ER Cloud gibt es nur Webadressen |
| Dozzle, Woodpecker CI | brauchen den Docker-Socket |
| Home Assistant, Zigbee2MQTT | brauchen Geräte oder Dateien des Hosts |
| Dev-Box | richtet für GateControl ein eigenes Netz ein |
| PostgreSQL, MariaDB, Redis | haben keine Weboberfläche und wären für andere Stacks nicht erreichbar; nimm sie in die Compose-Datei deiner Anwendung auf |

Hast du keine eigenen Hosts, zeigt der Katalog nur, was in der CON10ER Cloud läuft. Eigene Kataloge ordnet CON10ER nach denselben Regeln ein.

## Signiert {#signiert}

Der offizielle Katalog ist mit einem **ed25519-Schlüssel des CON10ER-Projekts signiert**. Beim Start prüft der Server die Signatur und jede Datei des Katalogs; stimmt etwas nicht, nutzt er den Katalog nicht und zeigt den Fehler unter **Kataloge**. „signiert“ heißt: Die Vorlagen sind genau so, wie das Projekt sie veröffentlicht hat.

Neuere Versionen des offiziellen Katalogs kommen mit jedem Update von CON10ER. Wer dazwischen aktualisieren will, setzt `CON10ER_APP_CATALOG_URL` auf die Adresse eines signierten Katalog-Bündels; CON10ER lädt es alle sechs Stunden und nimmt es nur, wenn die Signatur stimmt und die Version neuer ist.

## Suchen und filtern {#filter}

Oben suchst du nach Namen, Beschreibung und Stichworten (z. B. „vpn“, „werbeblocker“), darunter filterst du nach Kategorie. **Katalog** schränkt auf den offiziellen oder einen eigenen Katalog ein. Eigene Kataloge aus Git stehen unter [Eigene Kataloge](hb:app-vorlagen/eigene-kataloge).
