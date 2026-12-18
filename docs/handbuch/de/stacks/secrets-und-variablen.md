---
title: Secrets und Variablen
summary: Passwörter und Schlüssel sicher in Stacks verwenden – mit verschlüsselten Secrets und der .env-Datei.
order: 60
runtimes: [docker]
related: [stacks/stack-anlegen, tresor/ueberblick, zugriff/benutzer-und-rollen, betrieb/sicherung]
open_in: /stacks
open_in_label: Stacks
keywords: [secret, secrets, passwort, variable, env, .env, umgebungsvariable, verschlüsselt, fehlt, pflicht, erwartet, interpolation]
updated: 0.5.0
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

## Was die Compose-Datei erwartet {#erwartet}

CON10ER liest aus der `compose.yaml`, welche Variablen sie nutzt, und zeigt für jede den Stand:

| Schreibweise | Bedeutung ohne Wert |
| --- | --- |
| `${NAME}`, `$NAME` | bleibt leer (Warnung) |
| `${NAME:-standard}`, `${NAME-standard}` | der Standardwert gilt |
| `${NAME:?}`, `${NAME:?Hinweis}` | **Pflicht:** Compose startet nicht, auch nicht mit leerem Wert |
| `${NAME?}` | **Pflicht:** Compose startet nicht, ein leerer Wert ist erlaubt |
| `${NAME:+anders}` | optional, nichts passiert |

Fehlende Variablen stehen im Tab **Secrets** bzw. **.env** oben im Kasten **Von der Compose-Datei erwartet**: Der Name ist schon eingetragen, du gibst nur noch den Wert ein und klickst **Alle speichern**. Secrets werden verschlüsselt gespeichert, `.env`-Werte ans Ende der `.env` geschrieben (eine leere Zeile `NAME=` wird ersetzt), danach wird der Entwurf gespeichert. Die Tabs zeigen die Zahl, etwa „Secrets 0 · 5 fehlen“. Im Kasten **Prüfung** rechts führt jeder fehlende Name direkt zu seinem Feld; grün „Alle Variablen gesetzt“ erscheint nur, wenn wirklich keine fehlt.

Ob ein Wert ein Secret oder ein `.env`-Eintrag sein sollte, schlägt CON10ER am Namen vor; du stellst es pro Zeile mit **Als .env-Wert** bzw. **Als Secret** um:

- **Secret**, wenn ein Namensteil `SECRET`, `PASSWORD`, `PASSWD`, `TOKEN` oder `CREDENTIAL` enthält oder `PASS`, `PWD`, `KEY`, `APIKEY`, `PRIVATE`, `SALT`, `PEPPER` oder `DSN` ist (`STRIPE_WEBHOOK_SECRET`, `DB_PASSWORD`, `LICENSE_KEY`).
- **.env**, wenn ein Teil `PUBLIC` ist oder der letzte Teil nur auf etwas zeigt: `FILE`, `PATH`, `DIR`, `NAME`, `USER`, `HOST`, `PORT`, `URL`, `ID` und ähnliche (`PASSWORD_FILE`, `SSH_KEY_PATH`, `DB_USER`).
- **Kennungen von Schlüsselpaaren** (`…CLIENT_ID`, `…ACCESS_KEY_ID`, `…APP_ID`) werden nur Secret, wenn die Datei auch die geheime Hälfte mit demselben Präfix nutzt (`STRIPE_CLIENT_ID` mit `STRIPE_CLIENT_SECRET`, `AWS_ACCESS_KEY_ID` mit `AWS_SECRET_ACCESS_KEY`).

Der KI-Assistent und MCP-Clients lesen dieselbe Liste mit dem Werkzeug `stack_variables` (REST: `GET /api/v1/stacks/{id}/variables`): Namen, Stand, Pflicht und Vorschlag, nie Werte.

## Aus dem Tresor {#tresor}

Ein Secret ist entweder ein **eigener Wert** nur für diesen Stack oder ein **Verweis auf den Tresor**. Beim Verweis wählst du unter **Woher kommt der Wert?** die Option **Aus dem Tresor**, suchst den Eintrag und – bei Benutzer + Passwort, Registry- und Git-Zugängen – das **Feld** (Benutzername oder Passwort). Der Wert wird erst beim Deploy auf dem Server eingesetzt und lässt sich im Stack nicht anzeigen.

- Erneuerst du den Wert im Tresor, zeigt der Tab **Secrets** „… hat einen neuen Wert“ mit **Jetzt neu starten**, siehe [Werte erneuern](hb:tresor/erneuern#neustart).
- Hat ein eigener Wert denselben Inhalt wie ein Secret in einem anderen Stack, steht dort „Gleicher Wert auch in …“. **In Tresor verschieben** macht daraus einen Tresor-Eintrag; auf Wunsch verweisen danach alle Stacks mit diesem Wert darauf. Das erkennt CON10ER für Werte, die ab 0.5.0 gesetzt wurden.
- Einträge, mit denen die KI schreiben darf, lassen sich nicht verwenden. Die erlaubten Ziele eines Eintrags gelten im Container nicht – nimm nur Einträge, die für diesen Stack gedacht sind.

Einen Tresor-Eintrag verwenden darf, wer `stack:write` für den Host und `vault:manage` hat.

## Wer Secrets sieht {#rechte}

Eigene Werte anzeigen darf nur, wer `stack:secrets.read` hat; Werte aus dem Tresor zeigt CON10ER niemandem. Der KI-Assistent bekommt Secret-Werte nie; bekannte Werte werden in seinen Ausgaben durch `[REDACTED]` ersetzt.

> [!ACHTUNG]
> Secrets sind mit dem Hauptschlüssel von CON10ER verschlüsselt. Geht `secret.key` verloren, sind sie nicht mehr lesbar. Sichere den Schlüssel getrennt, siehe [CON10ER sichern](hb:betrieb/sicherung).
