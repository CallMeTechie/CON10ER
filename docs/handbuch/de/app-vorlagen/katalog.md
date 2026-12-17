---
title: Der App-Katalog
summary: Fertige Stacks aus Vorlagen – Nextcloud, Gitea, Vaultwarden, Paperless-ngx und mehr. Was im offiziellen Katalog steckt, was „signiert“ bedeutet und woher die Images kommen.
order: 10
runtimes: [docker]
related: [app-vorlagen/installieren, app-vorlagen/eigene-kataloge, vorlagen-schreiben/format]
open_in: /apps
open_in_label: Apps
keywords: [apps, app-katalog, vorlage, template, nextcloud, gitea, vaultwarden, paperless, immich, wordpress, signiert, katalog]
updated: 0.4.0
questions: Welche Apps kann ich mit einem Klick installieren? | Was bedeutet „signiert“ beim Katalog?
---

Unter **Apps** findest du fertige Stacks: Vorlagen, aus denen CON10ER mit wenigen Angaben einen normalen Compose-Stack macht. Du füllst ein Formular aus, siehst die Vorschau und installierst. Danach ist die App ein Stack wie jeder andere – mit Revisionen, Secrets, Domain und Backup.

## Die Apps nutzen offizielle Images {#images}

CON10ER liefert keine Fremdsoftware mit. Jede Vorlage nutzt das **offizielle Image** des Herstellers, immer mit festem Tag (nie `latest`). Erst wenn du installierst, lädt der Host das Image aus der Registry des Herstellers. Du entscheidest also bewusst, welche Software läuft.

## Der offizielle Katalog {#offiziell}

Der offizielle Katalog ist Teil von CON10ER. Er enthält zwölf Apps:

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

Die Kachel zeigt die Version der App und wie oft sie in deinem Mandanten installiert ist.

## Signiert {#signiert}

Der offizielle Katalog ist mit einem **ed25519-Schlüssel des CON10ER-Projekts signiert**. Beim Start prüft der Server die Signatur und jede Datei des Katalogs; stimmt etwas nicht, nutzt er den Katalog nicht und zeigt den Fehler unter **Kataloge**. „signiert“ heißt: Die Vorlagen sind genau so, wie das Projekt sie veröffentlicht hat.

Neuere Versionen des offiziellen Katalogs kommen mit jedem Update von CON10ER. Wer dazwischen aktualisieren will, setzt `CON10ER_APP_CATALOG_URL` auf die Adresse eines signierten Katalog-Bündels; CON10ER lädt es alle sechs Stunden und nimmt es nur, wenn die Signatur stimmt und die Version neuer ist.

## Suchen und filtern {#filter}

Oben suchst du nach Namen und Beschreibung, darunter filterst du nach Kategorie. **Katalog** schränkt auf den offiziellen oder einen eigenen Katalog ein. Eigene Kataloge aus Git stehen unter [Eigene Kataloge](hb:app-vorlagen/eigene-kataloge).
