---
title: Dev-Box (Debian)
summary: Ein Debian fürs Terminal, vorbereitet für Claude Code – installieren, anmelden, mit GateControl verbinden, per SSH arbeiten, aktualisieren und sichern.
order: 27
runtimes: [docker]
related: [app-vorlagen/installieren, app-vorlagen/aktualisieren, container/logs-und-terminal]
open_in: /apps
open_in_label: Apps
keywords: [dev-box, claude code, claude, debian, terminal, ssh, tmux, gatecontrol, agent, entwickeln, node, python, github]
updated: 0.12.0
questions: Wie nutze ich Claude Code in CON10ER? | Wie verbinde ich die Dev-Box mit GateControl? | Was bleibt in der Dev-Box nach einem Update erhalten?
---

Die Dev-Box ist ein **Debian zum Entwickeln im Terminal**. Dabei sind Git, GitHub CLI (`gh`), Node.js, Python, ein C/C++-Compiler, ripgrep, tmux und der GateControl-Agent. Sie ist vorbereitet, um **Claude Code** zu nutzen: Der Container installiert es beim ersten Start mit dem Installer von Anthropic. Im Image steckt es nicht, und CON10ER ändert nichts daran.

Du brauchst einen eigenen Host (in der CON10ER Cloud gibt es die Dev-Box nicht) mit mindestens **4 GB RAM** und für Claude Code einen eigenen Zugang bei Anthropic – ein Abo oder einen API-Schlüssel.

## Installieren {#installieren}

1. Öffne **Apps › Dev-Box (Debian)** und wähle den Host.
2. Nutzt du GateControl, füll die Felder dazu aus ([siehe unten](#gatecontrol)). Sonst lass sie leer.
3. Klick auf **Installieren**. Eine Domain oder ein Port ist nicht nötig.

Der erste Start lädt Claude Code. Im Log des Containers steht „Claude Code ist bereit“, sobald es so weit ist. Fehlt gerade das Internet, startet die Dev-Box trotzdem und versucht es später von selbst wieder.

## Mit Claude Code arbeiten {#claude-code}

1. Öffne im Stack den Container und dort [Logs & Terminal](hb:container/logs-und-terminal#terminal). Du landest als Benutzer `dev` im Ordner `~/projects`.
2. Gib `claude` ein.
3. Melde dich an: Öffne den angezeigten Link im Browser und füg den Code im Terminal ein. Das machst du nur einmal; die Anmeldung liegt im Volume `home`.

Schließt du das Terminal, endet auch, was darin läuft. Mit **tmux** arbeitet es weiter: Gib zuerst `tmux new -A -s arbeit` ein und danach `claude`. Mit demselben Befehl kommst du später zurück.

> [!HINWEIS]
> CON10ER fragt keine Zugangsdaten von Anthropic ab. Terminal-Sitzungen werden aber standardmäßig [aufgezeichnet](hb:container/logs-und-terminal#terminal): Wer das Audit-Log lesen darf, sieht, was im Terminal stand.

## Mit GateControl verbinden {#gatecontrol}

Mit GateControl erreichst du die Dev-Box per SSH im Plugin **Fernzugriff**, ohne einen Port zu öffnen.

1. Erzeuge im Portal von GateControl unter **Meine Geräte › Gerät hinzufügen** einen Code. Er gilt 10 Minuten und nur einmal.
2. Trag im Formular der Dev-Box die **GateControl-Adresse** und den **Geräte-Code** ein und installiere.

Die Dev-Box meldet sich beim Start an und gibt SSH für `dev` frei. `gatecontrol-agent status` zeigt im Terminal den Stand.

**Der Code war abgelaufen oder falsch?** Die Dev-Box läuft trotzdem. Erzeuge einen neuen Code und gib im Terminal ein:

```bash Terminal der Dev-Box
gatecontrol-connect 7F3A-91C2-0B5D-E448
```

**GateControl erst später?** Ohne GateControl-Adresse bekommt der Container keine Rechte am Netz. Trag sie im Stack beim Dienst `dev-box` nach, deploye und verbinde dich danach mit `gatecontrol-connect https://gate.example.org <code>`:

```yaml compose.yaml
    cap_add:
      - NET_ADMIN
```

Der Host braucht einen **Kernel mit WireGuard** (alle aktuellen Linux-Kernel ab 5.6). Fehlt er, steht im Log „WireGuard not up“.

## SSH über GateControl {#ssh}

Zum Verbinden fragt der Fernzugriff nach dem Code der Dev-Box: `gatecontrol-agent code` zeigt ihn. Danach wartet die Anfrage **30 Sekunden auf deine Bestätigung** im Terminal der Dev-Box:

```bash Terminal der Dev-Box
gatecontrol-agent requests
sudo gatecontrol-agent allow <id>
```

Willst du nicht jedes Mal bestätigen, schalte im Formular **SSH ohne Rückfrage** ein oder gib später `sudo gatecontrol-agent confirm code` ein. Dann genügt der Code: **Wer ihn hat, ist ohne Rückfrage in der Dev-Box** und kann dort alles, was du kannst. `sudo gatecontrol-agent confirm ask` schaltet zurück.

Der SSH-Dienst startet erst, wenn in `~/.ssh/authorized_keys` ein Schlüssel steht. Er nimmt nur Schlüssel an, nur für `dev`, nie Passwörter und nie root. Der Schlüssel von GateControl gilt nur vom GateControl-Server aus. Auf dem Host ist kein Port offen; andere Container im selben Netz sehen den Dienst, kommen ohne Schlüssel aber nicht hinein.

## Aktualisieren {#update}

Claude Code aktualisiert sich selbst. Debian, die Werkzeuge und den GateControl-Agenten erneuert ein [Update der App](hb:app-vorlagen/aktualisieren).

| Bleibt erhalten | Ist nach einem Update weg |
|---|---|
| alles in `/home/dev`: Projekte, Claude Code, Anmeldungen, `npm install -g` | mit `sudo apt install` installierte Pakete – installiere sie danach neu |
| die Verbindung zu GateControl und der SSH-Host-Schlüssel (Volume `state`) | andere Dateien außerhalb von `/home/dev` |

Laufende Programme enden bei einem Update. Speichere vorher.

## Sichern {#sicherung}

Die Sicherung umfasst beide Volumes. Sie enthält damit auch deine **Zugangsdaten**: die Anmeldung bei Claude Code, das GitHub-Token, SSH-Schlüssel und das Token von GateControl. Nutze ein verschlüsseltes Backup-Ziel und gib nur Personen Zugriff, denen du diese Zugänge anvertraust.

## Sicherheit {#sicherheit}

- **Claude Code kann in der Dev-Box alles, was du dort kannst.** `dev` darf ohne Passwort `sudo` nutzen, damit sich Werkzeuge installieren lassen. In der Dev-Box ist `dev` also so gut wie root und kann auch das Token von GateControl lesen und Verbindungen bestätigen. Auf den Host kommt es damit nicht: Der Container hat keinen Zugriff auf Docker und läuft nicht privilegiert.
- **Leg keine Zugänge zu Produktivsystemen hinein** – keine Kundendaten, keine Schlüssel mit vollen Rechten. Nimm für GitHub ein Token, das nur die nötigen Repositorys erreicht.
- **Netz:** Die Dev-Box erreicht das Internet und die Netze des Hosts wie jeder andere Container. Mit GateControl kommt das VPN dazu, soweit GateControl es dem Gerät erlaubt.
- **Terminal:** Wer in CON10ER das Recht `container:exec` für den Host hat, öffnet auch die Dev-Box und arbeitet mit deinen Anmeldungen.

Willst du die Verbindung beenden, gib `sudo gatecontrol-agent unenroll` ein und sperre das Gerät in GateControl unter **Meine Geräte**.
