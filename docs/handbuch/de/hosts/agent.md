---
title: Weitere Hosts mit dem Agenten
summary: Binde weitere Server über den CON10ER-Agenten an, mit Docker oder Podman. Er baut eine ausgehende, verschlüsselte Verbindung auf – auf dem Host musst du keinen Port öffnen.
order: 20
runtimes: [docker, podman]
related: [hosts/docker, hosts/podman, hosts/docker-tcp, hosts/swarm, hosts/kubernetes, hosts/labels, betrieb/update, zugriff/host-terminal]
open_in: /hosts/new
open_in_label: Host hinzufügen
keywords: [agent, host hinzufügen, remote, registrieren, enrollment, token, fingerprint, mtls, con10er-agent, verbindungsart, später verbinden]
updated: 0.2.0
questions: Wie binde ich meinen zweiten Server an? | Warum verbindet sich mein Agent nicht?
---

Mit dem **Agenten** verwaltest du beliebig viele weitere Server mit Docker oder Podman. Der Agent ist ein kleiner Container auf dem jeweiligen Server. Er meldet sich bei CON10ER an und reicht nur erlaubte Docker-Befehle weiter.

Für einen Docker Swarm läuft der Agent auf einem Manager-Node, siehe [Swarm](hb:hosts/swarm). Kubernetes-Cluster brauchen keinen Agenten: CON10ER spricht direkt mit dem API-Server, siehe [Kubernetes](hb:hosts/kubernetes).

Den Server, auf dem CON10ER selbst läuft, brauchst du nicht anzubinden: Er ist als Umgebung `local` schon da, siehe [Dieser Server](hb:hosts/docker).

![Der Agent verbindet sich von sich aus mit CON10ER. Auf dem Host wird kein Port geöffnet.](agent-de.svg)

## Host hinzufügen {#hinzufuegen}

1. Öffne **Hosts** und klicke auf **Host hinzufügen**. [In CON10ER öffnen: Host hinzufügen](app:/hosts/new)
2. Wähle unter **1 · Verbindungsart** die Karte **Agent**. Sie ist als „Empfohlen“ markiert und schon ausgewählt.
3. Wähle bei **Laufzeit auf dem Host**, ob dort **Docker** oder **Podman** läuft.
4. Trage rechts unter **3 · Name und Labels** einen Namen ein, optional Standort und Labels.
5. Klicke auf **Host hinzufügen**. CON10ER zeigt jetzt den Befehl für den Agenten.
6. Kopiere den Befehl und führe ihn auf dem neuen Server aus.
7. Warte kurz: Sobald der Agent verbunden ist, zeigt CON10ER „… ist verbunden“.

Damit das klappt, muss der neue Server CON10ER unter der Adresse aus `CON10ER_PUBLIC_URL` erreichen, zum Beispiel `https://con10er.example.com`.

Hast du gerade keinen Zugriff auf den Server, klicke auf **Später verbinden**. Der Host steht dann mit dem Status **Wartet** in der Liste. Mit **Registrieren** an seiner Karte holst du dir später einen neuen Befehl.

> [!TIPP]
> Für Podman-Hosts erzeugt CON10ER einen `podman run`-Befehl. Was du bei rootless Podman ändern musst, steht unter [Podman](hb:hosts/podman#agent).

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

Der Agent erzeugt seinen Schlüssel selbst und bekommt ein Zertifikat für 90 Tage, das er automatisch erneuert. Die Verbindung ist ein WebSocket mit gegenseitig geprüftem TLS 1.3. Der Agent lässt nur die Docker-Befehle durch, die CON10ER braucht. Plugins, `docker swarm init`, `join` und `leave` sowie das Entfernen von Nodes sind gesperrt. Swarm-Services, Configs und Secrets erreicht CON10ER nur, wenn der Agent auf einem Manager-Node läuft; mit `CON10ER_AGENT_DENY_PRIVILEGED` lassen sich Services gar nicht anlegen oder ändern.

> [!TIPP]
> Mit `CON10ER_AGENT_DENY_PRIVILEGED=true` weist der Agent zusätzlich privilegierte Container ab, die den Host übernehmen könnten. Schwachstellen-Scans brauchen allerdings den Docker-Socket und laufen mit dieser Option nicht.

## Wenn der Agent nicht verbindet {#probleme}

- **Token abgelaufen:** Neues Token erzeugen und den Befehl erneut ausführen.
- **Server nicht erreichbar:** Prüfe vom Host aus `curl https://con10er.example.com/healthz`.
- **Fingerprint passt nicht:** Der Befehl stammt von einer anderen CON10ER-Installation oder jemand sitzt dazwischen. Nicht übergehen.
- **Host entfernt:** Das Zertifikat des Agenten wird widerrufen. Zum erneuten Anbinden den Host neu hinzufügen.
