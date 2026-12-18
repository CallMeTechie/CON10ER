---
title: Konfiguration
summary: CON10ER stellst du mit Umgebungsvariablen CON10ER_* ein. Hier stehen die wichtigsten; die vollständige Liste liegt in docs/konfiguration.md.
order: 20
related: [betrieb/installation, betrieb/reverse-proxy, betrieb/haertung]
open_in: /settings
open_in_label: Einstellungen
keywords: [konfiguration, umgebungsvariable, env, CON10ER_PUBLIC_URL, CON10ER_LISTEN, data dir, einstellungen]
updated: 0.4.3
---

Fast alles, was den Server betrifft, stellst du mit **Umgebungsvariablen** ein, etwa in der `.env` neben der Compose-Datei. Was der Server in der Oberfläche anbietet (Anmeldung, Zertifikate, Registries, KI-Anbindung, Updates, Lizenz), stellst du unter **Einstellungen › Server** ein; diesen Teil sehen nur Betreiber. Benutzer verwaltest du unter **Einstellungen › Mandant › Benutzer & Rollen**, dein eigenes Konto unter **Einstellungen › Persönlich**.

## Die wichtigsten Variablen {#wichtig}

| Variable | Standard | Bedeutung |
|---|---|---|
| `CON10ER_PUBLIC_URL` | – | Adresse, unter der Browser und Agenten CON10ER erreichen |
| `CON10ER_LISTEN` | `:8080` | Adresse des HTTP-Servers |
| `CON10ER_DATA_DIR` | `/data` im Image | Datenverzeichnis |
| `CON10ER_DB_DRIVER` | `sqlite` | `sqlite` oder `postgres` |
| `CON10ER_SECRET_KEY` | – | Hauptschlüssel; ohne Angabe wird `secret.key` erzeugt |
| `CON10ER_TRUSTED_PROXIES` | – | Adressen von Reverse-Proxys |
| `CON10ER_LOCAL_DOCKER` | `true` | lokalen Docker als Umgebung `local` einbinden |
| `CON10ER_STACKS_HOST_DIR` | `/opt/con10er/stacks` | wohin relative Pfade in Stacks zeigen |
| `CON10ER_LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error` |

## Ausgehende Verbindungen {#netz}

Zum Schutz deines Heimnetzes sperrt CON10ER Ziele in privaten Netzen für Git, Benachrichtigungen, Anmeldeanbieter, Registries, Backups und den Modellanbieter. Freigeben kannst du sie pro Bereich mit `CON10ER_<BEREICH>_ALLOW_PRIVATE=true` oder einzelne Hosts mit `CON10ER_<BEREICH>_ALLOW_HOSTS`, etwa `CON10ER_GIT_ALLOW_PRIVATE=true` für ein Gitea im LAN.

## Die vollständige Liste {#referenz}

Alle Variablen mit Formaten und Grenzen stehen in [docs/konfiguration.md](https://github.com/CallMeTechie/CON10ER/blob/main/docs/konfiguration.md).
