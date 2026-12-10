---
title: Weitere Hosts mit dem Agenten
summary: Binde weitere Server über den CON10ER-Agenten an. Er baut eine ausgehende, verschlüsselte Verbindung auf – auf dem Host musst du keinen Port öffnen.
order: 20
runtimes: [docker]
related: [hosts/docker, hosts/labels, betrieb/update, zugriff/host-terminal]
open_in: /hosts
open_in_label: Hosts
keywords: [agent, host hinzufügen, remote, registrieren, enrollment, token, fingerprint, mtls, con10er-agent]
updated: 0.2.0
questions: Wie binde ich meinen zweiten Server an? | Warum verbindet sich mein Agent nicht?
---

Mit dem **Agenten** verwaltest du beliebig viele weitere Docker-Server. Der Agent ist ein kleiner Container auf dem jeweiligen Server. Er meldet sich bei CON10ER an und reicht nur erlaubte Docker-Befehle weiter.

![Der Agent verbindet sich von sich aus mit CON10ER. Auf dem Host wird kein Port geöffnet.](agent-de.svg)

## Host hinzufügen {#hinzufuegen}

1. Öffne **Hosts** und klicke auf **Host hinzufügen**. [In CON10ER öffnen: Hosts](app:/hosts)
2. Vergib einen Namen und klicke auf **Befehl erzeugen**.
3. Kopiere den Befehl und führe ihn auf dem neuen Server aus.
4. Warte kurz: Sobald der Agent verbunden ist, zeigt CON10ER „… ist verbunden“.

Damit das klappt, muss der neue Server CON10ER unter der Adresse aus `CON10ER_PUBLIC_URL` erreichen, zum Beispiel `https://con10er.example.com`.

## Der Name {#name}

Der Name erscheint überall: in Listen, bei Stacks, Backups und im Audit-Log. Wähle etwas Sprechendes wie `web-01` oder `nas-keller`. Erlaubt sind 1 bis 64 Zeichen. Umbenennen kannst du später jederzeit.

## Der Befehl {#befehl}

Der Befehl startet den Agenten mit drei Angaben:

- **Server-Adresse** (`CON10ER_SERVER_URL`): wohin sich der Agent verbindet.
- **Einmal-Token** (`CON10ER_ENROLL_TOKEN`): gilt 15 Minuten und nur ein einziges Mal.
- **CA-Fingerprint** (`CON10ER_CA_FINGERPRINT`): damit prüft der Agent, dass er wirklich mit deinem CON10ER spricht.

```bash Terminal
docker run -d --name con10er-agent --restart unless-stopped \
  -v /var/run/docker.sock:/var/run/docker.sock \
  -v con10er-agent:/var/lib/con10er-agent \
  --read-only --security-opt no-new-privileges:true \
  -e CON10ER_SERVER_URL=https://con10er.example.com \
  -e CON10ER_ENROLL_TOKEN=<token> \
  -e CON10ER_CA_FINGERPRINT=<fingerprint> \
  ghcr.io/callmetechie/con10er-agent:0.2.0
```

Statt `docker run` kannst du auch die **Compose-Variante** kopieren. Ist das Token abgelaufen, erzeugst du mit **Neuer Token** ein neues.

## Wie die Verbindung geschützt ist {#sicherheit}

Der Agent erzeugt seinen Schlüssel selbst und bekommt ein Zertifikat für 90 Tage, das er automatisch erneuert. Die Verbindung ist ein WebSocket mit gegenseitig geprüftem TLS 1.3. Docker-Befehle für Swarm, Plugins, Secrets und Configs sind im Agenten gesperrt.

> [!TIPP]
> Mit `CON10ER_AGENT_DENY_PRIVILEGED=true` weist der Agent zusätzlich privilegierte Container ab, die den Host übernehmen könnten. Schwachstellen-Scans brauchen allerdings den Docker-Socket und laufen mit dieser Option nicht.

## Wenn der Agent nicht verbindet {#probleme}

- **Token abgelaufen:** Neues Token erzeugen und den Befehl erneut ausführen.
- **Server nicht erreichbar:** Prüfe vom Host aus `curl https://con10er.example.com/healthz`.
- **Fingerprint passt nicht:** Der Befehl stammt von einer anderen CON10ER-Installation oder jemand sitzt dazwischen. Nicht übergehen.
- **Host entfernt:** Das Zertifikat des Agenten wird widerrufen. Zum erneuten Anbinden den Host neu hinzufügen.
