---
title: Secrets und Variablen
summary: Passwörter und Schlüssel sicher in Stacks verwenden – mit verschlüsselten Secrets und der .env-Datei.
order: 60
runtimes: [docker]
related: [stacks/stack-anlegen, zugriff/benutzer-und-rollen, betrieb/sicherung]
open_in: /stacks
open_in_label: Stacks
keywords: [secret, secrets, passwort, variable, env, .env, umgebungsvariable, verschlüsselt]
updated: 0.2.0
---

Passwörter gehören nicht in die `compose.yaml`. Dafür hat jeder Stack **Secrets**.

## Secret anlegen {#secret}

1. Öffne den Stack und wähle **Secrets**.
2. Klicke auf **Secret hinzufügen**, gib Namen und Wert ein.
3. Nutze es in der Compose-Datei als `${NAME}`.

```yaml compose.yaml
services:
  db:
    image: postgres:17
    environment:
      POSTGRES_PASSWORD: ${DB_PASSWORD}
```

Secrets werden verschlüsselt gespeichert und beim Deploy nur als Umgebungsvariablen an Compose übergeben, nie als Datei auf den Host geschrieben. Ein neuer Wert wirkt beim nächsten Deploy.

## Variablen in der .env {#env}

Alles, was kein Geheimnis ist, schreibst du in die `.env` des Stacks, etwa `TZ=Europe/Berlin`. Fehlt eine Variable, warnt der Deploy-Dialog: „Nicht gesetzt, bleibt leer“.

## Wer Secrets sieht {#rechte}

Werte anzeigen darf nur, wer `stack:secrets.read` hat. Der KI-Assistent bekommt Secret-Werte nie; bekannte Werte werden in seinen Ausgaben durch `[REDACTED]` ersetzt.

> [!ACHTUNG]
> Secrets sind mit dem Hauptschlüssel von CON10ER verschlüsselt. Geht `secret.key` verloren, sind sie nicht mehr lesbar. Sichere den Schlüssel getrennt, siehe [CON10ER sichern](hb:betrieb/sicherung).
