---
title: Podman
summary: Verwalte Podman-Hosts wie Docker-Hosts – über den Agenten, über den Podman-Socket auf diesem Server oder per TCP mit TLS. Unterstützt ab Podman 4.1.
order: 30
runtimes: [podman]
related: [hosts/agent, hosts/docker-tcp, hosts/docker, stacks/was-ist-ein-stack]
open_in: /hosts/new?type=podman
open_in_label: Host hinzufügen
keywords: [podman, rootless, rootful, podman socket, podman.sock, libpod, quadlet, podman-restart, selinux, xdg_runtime_dir]
updated: 0.4.0
questions: Funktioniert CON10ER mit Podman? | Wie binde ich rootless Podman an?
---

Podman ist eine Alternative zu Docker. Es läuft ohne zentralen Dienst und gern ohne root. Über seinen Socket bietet Podman eine Docker-kompatible API an. Deshalb verwaltet CON10ER Podman-Hosts fast genauso wie Docker-Hosts: Container, Stacks, Images, Volumes, Dateien, Backups und Scans.

CON10ER erkennt Podman selbst an der Versionsauskunft und zeigt beim Host das Badge **Podman**. Unterstützt wird **Podman 4.1** oder neuer. Bei älteren Versionen warnt der Verbindungstest, weil `docker compose` damit nicht zuverlässig läuft.

## Den Podman-Socket einschalten {#socket-einschalten}

Egal welche Verbindung du wählst: Der Podman-Socket muss laufen. Auf dem Podman-Host schaltest du ihn so ein:

```bash Terminal
# rootful: /run/podman/podman.sock
sudo systemctl enable --now podman.socket

# rootless: $XDG_RUNTIME_DIR/podman/podman.sock
systemctl --user enable --now podman.socket
```

Rootless heißt: Die Container laufen mit den Rechten deines Benutzers statt als root. Das ist sicherer, hat aber ein paar Grenzen, siehe [Unterschiede zu Docker](#unterschiede).

## Welche Verbindung passt? {#verbindung}

Wähle unter **Host hinzufügen** die Karte **Podman**. Darunter entscheidest du, wie CON10ER Podman erreicht:

| Verbindung | Wann | Was fehlt |
|---|---|---|
| **Über den Agenten** (empfohlen) | Podman auf einem anderen Server, auch hinter NAT oder Firewall | nichts |
| **Socket auf diesem Server** | Podman läuft auf derselben Maschine wie CON10ER | Host-Terminal |
| **TCP mit TLS** | Bestandshosts, auf denen kein Agent laufen soll | Host-Statistik, Host-Terminal |

## Über den Agenten {#agent}

1. Öffne **Hosts** und klicke auf **Host hinzufügen**. [In CON10ER öffnen: Host hinzufügen](app:/hosts/new?type=podman)
2. Wähle die Karte **Podman** und darunter **Über den Agenten**.
3. Trage rechts unter **3 · Name und Labels** einen Namen ein, optional Standort und Labels.
4. Klicke auf **Host hinzufügen**. CON10ER zeigt einen `podman run`-Befehl.
5. Führe den Befehl auf dem Podman-Host aus. Er ist 15 Minuten gültig.
6. Sobald der Agent verbunden ist, zeigt CON10ER „… ist verbunden“.

Der Befehl bindet den Podman-Socket als `/var/run/docker.sock` in den Agenten ein:

```bash Terminal
podman run -d --name con10er-agent --restart unless-stopped --network podman \
  -v /run/podman/podman.sock:/var/run/docker.sock \
  -v con10er-agent:/var/lib/con10er-agent \
  --read-only --security-opt no-new-privileges:true \
  --security-opt label=disable \
  -e CON10ER_SERVER_URL=https://con10er.example.com \
  -e CON10ER_ENROLL_TOKEN=<token> \
  -e CON10ER_CA_FINGERPRINT=<fingerprint> \
  ghcr.io/callmetechie/con10er-agent:0.2.0
```

`--security-opt label=disable` ist nötig, weil SELinux dem Agenten sonst den Zugriff auf den Socket verweigert. `--network podman` setzt den Agenten in das Bridge-Netz von Podman; nur von dort erreicht CON10ER Edge die Projektnetze, besonders bei rootless Podman. Bei rootless Podman ersetzt du `/run/podman/podman.sock` durch `$XDG_RUNTIME_DIR/podman/podman.sock` und führst den Befehl als dein Benutzer aus.

> [!TIPP]
> Podman startet Container nach einem Neustart des Hosts nicht von selbst, auch nicht mit `--restart unless-stopped`. Schalte dafür `podman-restart.service` ein (`sudo systemctl enable podman-restart.service`, rootless mit `systemctl --user`) oder lege für den Agenten eine Quadlet-Unit an.

Läuft der Agent ohne Container direkt unter systemd, sucht er den Socket selbst: zuerst `/var/run/docker.sock`, dann `/run/podman/podman.sock`, dann `$XDG_RUNTIME_DIR/podman/podman.sock`. Mit `CON10ER_DOCKER_HOST` gibst du ihn fest vor. Mehr zum Agenten steht unter [Weitere Hosts mit dem Agenten](hb:hosts/agent).

## Socket auf diesem Server {#socket}

Läuft Podman auf derselben Maschine wie CON10ER, brauchst du keinen Agenten. CON10ER spricht dann direkt mit dem Podman-Socket.

1. Öffne **Host hinzufügen** und wähle die Karte **Podman**, darunter **Socket auf diesem Server**.
2. Trage bei **Socket-Pfad** den Pfad ein. Die Knöpfe **rootful** und **rootless** setzen die üblichen Pfade `/run/podman/podman.sock` und `/run/user/1000/podman/podman.sock`.
3. Klicke auf **Verbindung testen**. CON10ER zeigt Podman-Version und Anzahl der Container.
4. Trage rechts einen Namen ein und klicke auf **Host hinzufügen**.

Läuft CON10ER als Container, muss der Socket im Container unter demselben Pfad liegen. Ergänze dafür in der Compose-Datei von CON10ER ein Volume und starte CON10ER neu:

```yaml docker-compose.yml
services:
  con10er:
    volumes:
      - /run/podman/podman.sock:/run/podman/podman.sock
```

> [!ACHTUNG]
> Der CON10ER-Prozess braucht Lese- und Schreibrechte auf den Socket. Wer den Socket bedienen kann, steuert alle Container dieses Podman. Bei rootful Podman entspricht das Root-Rechten auf dem Server.

Der Pfad muss absolut sein, zum Beispiel `/run/podman/podman.sock`. Den Pfad änderst du später unter **Bearbeiten → Verbindung → Ändern**.

## TCP mit TLS {#tcp}

Podman bietet seine API nicht in jeder Version selbst mit TLS an. Dann stellst du einen TLS-Terminator mit Client-Zertifikaten vor den Socket, zum Beispiel `socat`:

```bash Terminal
socat \
  OPENSSL-LISTEN:2376,reuseaddr,fork,verify=1,cert=server-cert.pem,key=server-key.pem,cafile=ca.pem \
  UNIX-CONNECT:/run/podman/podman.sock
```

In CON10ER wählst du dann **Podman** und darunter **TCP mit TLS**. Die Felder sind dieselben wie bei Docker: Host, Port (Standard 2376), `ca.pem`, `cert.pem` und `key.pem`. Wie du die Zertifikate erzeugst und Fehler findest, steht unter [Docker-TCP mit TLS](hb:hosts/docker-tcp).

## Unterschiede zu Docker {#unterschiede}

- **Stacks:** `docker compose` spricht mit dem Podman-Socket. Compose v2 braucht Podman 4.1 oder neuer. Mit Podman 4.9 zeigt `docker compose ps` veröffentlichte Ports nicht an. Die Ports funktionieren trotzdem.
- **Image-Namen:** Kurze Namen wie `busybox:1.37` löst Podman zu `docker.io/library/busybox:1.37` auf.
- **Scans:** Der Scanner bindet den Podman-Socket ein. Bei „Socket auf diesem Server“ ist das der eingetragene Pfad, sonst `/run/podman/podman.sock`. Rootless Podman hinter Agent oder TCP braucht dafür zusätzlich den rootful Socket.
- **Rootless:** Ports unter 1024 und Bind-Mounts außerhalb deines Benutzerverzeichnisses gehen nur mit Freigabe. Für Ports setzt du zum Beispiel `net.ipv4.ip_unprivileged_port_start=80`, für Bind-Mounts brauchst du Rechte auf den Pfad.
- **Host-Terminal:** nur über den Agenten. Die Host-Statistik gibt es über den Agenten und beim Socket auf diesem Server.

> [!HINWEIS]
> Der KI-Assistent und der MCP-Server arbeiten auf Podman-Hosts genauso wie auf Docker-Hosts.

## Domains und CON10ER Edge {#domains}

Podman ist ab 0.4 offiziell unterstützt und getestet, rootful und rootless (Podman 4.9). Bei rootful Podman als Socket auf diesem Server leitet CON10ER Edge direkt weiter. Bei rootless Podman liegen die Container-Adressen im Netz-Namespace deines Benutzers: Edge braucht dann den Agenten als Container dieses Benutzers (mit `--network podman`). Die Hosts-Liste zeigt „rootless“ oder „rootful“ beim Host. Mehr unter [Plattformen und Eingang](hb:hosts/plattformen#docker-podman).
