---
title: API-Token für Automatisierung anlegen und sicher auf dem Server ablegen
summary: Schritt für Schritt – ein Token mit der Vorlage Server-Automatik anlegen, auf dem Server in einer geschützten Datei ablegen, damit deployen und ihn später erneuern oder widerrufen.
order: 22
related: [zugriff/dienstkonten-und-tokens, mcp/rest-api, zugriff/audit-log, zugriff/mein-konto]
open_in: /settings/tokens
open_in_label: Meine API-Zugänge
keywords: [api-token, token, automatisierung, skript, cron, ci/cd, pipeline, server, curl, deploy, bearer, c10t, nano, chmod, widerrufen, erneuern, rotieren, least privilege]
updated: 0.6.0
questions: Wie lege ich einen API-Token auf meinem Server ab? | Wie deploye ich einen Stack per Skript?
---

Diese Anleitung zeigt dir, wie ein Programm auf deinem Server – ein Skript, eine CI/CD-Pipeline oder ein kleiner Helfer – CON10ER sicher bedienen kann. Du brauchst dafür keine Programmierkenntnisse, nur ein Terminal auf dem Server (z. B. per SSH).

## Was ist ein API-Token? {#was}

Ein **API-Token** ist ein langes, zufälliges Passwort für Programme. Es beginnt immer mit `c10t_`. Ein Programm schickt das Token bei jedem Aufruf mit und handelt dann in deinem Namen.

Nimm ein Token, wenn etwas **ohne dich** laufen soll:

- ein Skript, das nach einem Image-Update einen Stack neu ausrollt,
- eine CI/CD-Pipeline, die nach jedem Git-Push deployt,
- ein Helfer auf dem Server, der Domains und Routen anlegt.

Drei Regeln machen Tokens sicher:

- **Nur das Nötige erlauben** (Least Privilege): Ein Token für Deploys braucht kein Recht, Benutzer zu verwalten. Wird das Token gestohlen, kann der Dieb nur das, was das Token darf.
- **Ablaufdatum setzen**: Ein Token mit 90 Tagen Laufzeit wird spätestens dann wertlos, auch wenn du es vergisst.
- **Widerrufen, was du nicht mehr brauchst**: Ein widerrufenes Token funktioniert sofort nicht mehr.

> [!TIPP]
> Läuft das Programm dauerhaft für das ganze Team, nimm statt deines persönlichen Tokens ein **Dienstkonto**. Dann hängt nichts an deiner Person, und das Audit-Log zeigt den Namen des Programms. Siehe [Dienstkonten und API-Tokens](hb:zugriff/dienstkonten-und-tokens). Das Anlegen des Tokens funktioniert dort genauso.

## Token anlegen {#anlegen}

1. Klick unten in der Seitenleiste auf das Menü mit deinem Namen und wähle **Persönliche Einstellungen**.
2. Wähle links unter **Persönlich** den Punkt **Meine API-Zugänge**. [In CON10ER öffnen: Meine API-Zugänge](app:/settings/tokens)
3. Klick auf **Token erstellen**.
4. **Name**: Schreib hinein, wofür das Token ist, z. B. `server-automatik-web01`. Den Namen siehst du später im Audit-Log.
5. **Gültigkeit**: Lass **90 Tage** stehen. Unter der Auswahl siehst du, bis wann das Token gilt.
6. Unter **Was soll der Token dürfen?** wähle die Vorlage **Server-Automatik (Deploy + Domains)**. Sie erlaubt genau vier Rechte: Stacks sehen (`stack:read`) und deployen (`stack:deploy`), Domains sehen (`proxy:read`) und verwalten (`proxy:manage`).
7. Unten im Dialog steht jetzt in einer Zeile, was das Token darf und bis wann es gilt. Passt das, klick auf **Token erstellen**.

Brauchst du etwas anderes, gibt es weitere Vorlagen: **Nur lesen**, **Stacks deployen**, **Domains & Routen verwalten** und **CI/CD mit Git**. Mit **Eigene Auswahl** suchst du dir die Rechte selbst aus. Vorlagen mit Rechten, die du selbst nicht hast, sind ausgegraut – ein Token darf nie mehr als sein Besitzer.

> [!ACHTUNG]
> Nach dem Erstellen zeigt CON10ER das Token **genau einmal** an. Gespeichert wird nur ein Hash, später lässt es sich nicht mehr anzeigen. Lass das Fenster offen, bis das Token auf dem Server liegt. Geht es verloren, widerrufe es und leg ein neues an.

## Token auf dem Server ablegen {#ablegen}

Das Token kommt in eine Datei, die nur `root` lesen darf. Melde dich als `root` auf dem Server an (oder wechsle mit `sudo -i` zu root).

1. Öffne eine neue, leere Datei im Editor nano:

```bash Terminal
nano /root/.con10er-token
```

2. Klick in CON10ER auf **Token kopieren** und füge das Token im Terminal ein (meist mit **Strg+Umschalt+V** oder Rechtsklick › Einfügen). Es muss in **einer Zeile** stehen und mit `c10t_` beginnen.
3. Speichern: Drück **Strg+O**, dann **Enter**.
4. nano beenden: Drück **Strg+X**.
5. Nur root darf die Datei lesen:

```bash Terminal
chmod 600 /root/.con10er-token
```

6. Prüf, dass wirklich etwas in der Datei steht:

```bash Terminal
wc -c /root/.con10er-token
```

Die Zahl vorne darf **nicht 0** sein. Ein Token hat 48 Zeichen, mit dem Zeilenende zeigt `wc` also `49`.

> [!HINWEIS]
> **Warum nicht `echo c10t_… > /root/.con10er-token`?** Alles, was du hinter `echo` tippst, speichert die Shell im Verlauf (`~/.bash_history`). Dort stünde das Token dann im Klartext, auch nachdem du die Datei gelöscht hast. Mit nano landet es nur in der Datei.

> [!HINWEIS]
> **Warum `wc -c`?** Manche Wege, ein Geheimnis einzugeben, zeigen nichts an, während du tippst oder einfügst (z. B. `read -s`). Schlägt das Einfügen dort still fehl, ist die Datei leer, und du merkst es erst, wenn das Skript scheitert. Mit nano siehst du das Token, und `wc -c` bestätigt es.

## Token testen {#testen}

Frag CON10ER, wer du bist. Ersetze `con10er.example.com` durch die Adresse, unter der du CON10ER im Browser öffnest:

```bash Terminal
curl -H "Authorization: Bearer $(cat /root/.con10er-token)" https://con10er.example.com/api/v1/auth/me
```

Kommt eine Antwort mit deinem Benutzernamen, funktioniert das Token. Bei `401` stimmt das Token nicht (leere Datei, abgeschnitten beim Einfügen, abgelaufen oder widerrufen). Bei `403` fehlt dem Token ein Recht.

Der Dialog nach dem Erstellen zeigt dir diesen Befehl unter **So nutzt du ihn** schon mit der richtigen Adresse zum Kopieren an.

## Einen Stack deployen {#deployen}

Jeder Stack hat eine ID. Du findest sie in der Adresszeile des Browsers, wenn du den Stack in CON10ER öffnest: Sie steht hinter `/stacks/`. So rollst du ihn neu aus und lädst vorher die neuesten Images:

```bash Terminal
curl -X POST \
  -H "Authorization: Bearer $(cat /root/.con10er-token)" \
  -H "Content-Type: application/json" \
  -d '{"pull":true}' \
  https://con10er.example.com/api/v1/stacks/STACK-ID/deploy
```

CON10ER antwortet sofort mit dem Vorgang (`"status":"running"` und einer `id`) und deployt im Hintergrund. Ob es geklappt hat, siehst du in CON10ER beim Stack unter den Vorgängen, oder per API unter `GET /api/v1/stacks/STACK-ID/operations/VORGANGS-ID` (`succeeded` oder `failed`). Ohne `"pull":true` werden die vorhandenen Images verwendet.

## Token nicht in der Prozessliste zeigen {#prozessliste}

Bei `curl -H "Authorization: Bearer $(cat …)"` setzt die Shell das Token in die Befehlszeile ein. Solange curl läuft, können andere Benutzer auf demselben Server es mit `ps` sehen. Bist du allein auf dem Server, ist das meist kein Problem. Sonst gib den Header über eine Konfiguration auf der Standardeingabe weiter. `printf` ist in die Shell eingebaut und erscheint nicht in der Prozessliste:

```bash Terminal
printf 'header = "Authorization: Bearer %s"\n' "$(cat /root/.con10er-token)" \
  | curl -K - https://con10er.example.com/api/v1/auth/me
```

Für den Deploy hängst du die übrigen Angaben wie gewohnt an:

```bash Terminal
printf 'header = "Authorization: Bearer %s"\n' "$(cat /root/.con10er-token)" \
  | curl -K - -X POST -H "Content-Type: application/json" -d '{"pull":true}' \
    https://con10er.example.com/api/v1/stacks/STACK-ID/deploy
```

## Erneuern und widerrufen {#erneuern}

**Erneuern**, bevor das Token abläuft (oder wenn du glaubst, jemand könnte es kennen):

1. Leg unter **Meine API-Zugänge** ein neues Token mit derselben Vorlage an.
2. Öffne die Datei mit `nano /root/.con10er-token`, lösch die alte Zeile (**Strg+K**), füge das neue Token ein, speichere mit **Strg+O**, **Enter** und beende mit **Strg+X**.
3. Prüf mit `wc -c` und dem Test von oben, dass es funktioniert.
4. Widerrufe erst dann das alte Token.

**Widerrufen**: Klick unter **Meine API-Zugänge** in der Zeile des Tokens auf **Widerrufen**. Programme, die es nutzen, bekommen ab sofort `401`. Lösch danach auch die Datei: `rm /root/.con10er-token`.

In der Liste siehst du bei jedem Token, wann es **zuletzt genutzt** wurde und wann es **abläuft**. Ein Token, das monatelang nicht genutzt wurde, kannst du meist widerrufen. Administratoren sehen alle Tokens des Mandanten unter **Einstellungen › Mandant › Benutzer & Rollen › API-Tokens**.

## Was das Audit-Log zeigt {#audit}

Das [Audit-Log](hb:zugriff/audit-log) findest du unter **Einstellungen › Mandant › Audit-Log des Mandanten**. Dort steht:

- `token.create` und `token.revoke`: Token angelegt oder widerrufen, mit Name, Besitzer, den erlaubten Rechten und dem Ablaufdatum in den Details,
- jede Änderung, die ein Programm mit dem Token macht, z. B. `stack.deploy`. Als **Akteur** steht dort dein Name, in den Details (Pfeil links aufklappen) der **Name des Tokens** (`tokenName`).

Mit **Aktion beginnt mit** `token.` siehst du nur die Token-Einträge.

Gib Tokens deshalb sprechende Namen: Dann siehst du im Audit-Log sofort, welches Skript auf welchem Server etwas getan hat.
