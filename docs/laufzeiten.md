# Laufzeiten: Docker, Podman und Docker-TCP

CON10ER verwaltet Docker- und Podman-Hosts. Neue Hosts legst du unter **Hosts → Host hinzufügen** an und wählst dort die
Verbindungsart. Docker Swarm ist seit M21 dabei (siehe [Docker Swarm](#swarm)); Kubernetes-Cluster (M22) bindet
CON10ER direkt über ihren API-Server an, mit Dienstkonto-Token oder Kubeconfig und ohne Agent (siehe Handbuch
„Kubernetes“ und [Konzept, M22](konzept.md#m22-kubernetes)).

## Verbindungsarten

| Verbindung | Wann | Was fehlt |
|---|---|---|
| **Agent** (empfohlen) | Hosts hinter NAT oder Firewall; der Agent verbindet sich ausgehend | nichts |
| **Socket auf diesem Server** | Podman (oder ein zweiter Docker) auf der Maschine, auf der CON10ER läuft | Host-Terminal |
| **Docker-TCP mit TLS** | Bestandshosts, auf denen kein Agent laufen soll | Host-Statistik, Host-Terminal |

Die eingebaute Umgebung „lokal“ (dieser Server, `CON10ER_DOCKER_HOST`) ist immer da und wird nicht über die Oberfläche
gelöscht.

Unter **Hosts** zeigt jede Umgebung ihre Laufzeit als farbiges Badge; die Listenansicht (Umschalter **Karten/Liste**)
nennt Verbindung und Engine-Version. Der Filter **Laufzeit** listet die Laufzeiten, die tatsächlich vorkommen.

## Docker-TCP mit TLS

Der Docker-Daemon muss auf TCP lauschen und nur Clients mit einem Zertifikat seiner CA annehmen:

```sh
dockerd -H unix:///var/run/docker.sock \
  -H tcp://0.0.0.0:2376 --tlsverify \
  --tlscacert=ca.pem --tlscert=server-cert.pem --tlskey=server-key.pem
```

Das Server-Zertifikat braucht den Namen oder die IP-Adresse, unter der CON10ER den Host erreicht, als
Subject Alternative Name. In CON10ER trägst du Host, Port (Standard 2376), `ca.pem`, `cert.pem` und `key.pem` ein und
testest die Verbindung. CON10ER speichert das Material verschlüsselt mit dem Server-Schlüssel (`CON10ER_SECRET_KEY`)
und zeigt den Schlüssel nie wieder an. Zertifikate erneuerst du im Bearbeiten-Panel des Hosts unter **Verbindung →
Ändern**; die neue Verbindung wird vor dem Speichern getestet.

Ohne Agent gilt:

- Container, Images, Netzwerke, Volumes, Logs und Container-Terminal laufen über die Docker-API.
- Stacks laufen mit `docker compose`; CON10ER gibt Compose einen privaten Socket, der über TLS weiterleitet.
- Dateien und Backups laufen über kurzlebige Hilfscontainer auf diesem Host. Die Hilfs-Images (Standard `busybox`
  und das restic-Image) müssen sich dort laden lassen.
- Scans starten einen Scanner-Container, der `/var/run/docker.sock` des Hosts einbindet.
- Host-Statistik und Host-Terminal gibt es nicht; dafür braucht es den Agenten.

## Podman

Unterstützt ab **Podman 4.1** (getestet mit 4.9.3). Podman stellt über seinen Socket eine Docker-kompatible API bereit;
CON10ER erkennt Podman an der Komponente „Podman Engine“ in der Versionsauskunft und zeigt das Badge „Podman“.

Socket einschalten:

```sh
sudo systemctl enable --now podman.socket          # rootful: /run/podman/podman.sock
systemctl --user enable --now podman.socket        # rootless: $XDG_RUNTIME_DIR/podman/podman.sock
```

### Über den Agenten

Unter „Host hinzufügen → Podman → Über den Agenten“ erzeugt CON10ER einen `podman run`-Befehl, der den Podman-Socket
als `/var/run/docker.sock` in den Agenten einbindet (`--security-opt label=disable` für SELinux). Bei rootless Podman
ersetzt du den Pfad durch `$XDG_RUNTIME_DIR/podman/podman.sock`. Damit der Agent einen Neustart übersteht, schalte
`podman-restart.service` ein oder lege eine Quadlet-Unit an. Läuft der Agent ohne Container (systemd), nimmt er ohne
`CON10ER_DOCKER_HOST` den ersten vorhandenen Socket aus `/var/run/docker.sock`, `/run/podman/podman.sock` und
`$XDG_RUNTIME_DIR/podman/podman.sock`.

### Socket auf diesem Server

Läuft Podman auf derselben Maschine wie CON10ER, trägst du nur den Socket-Pfad ein. Läuft CON10ER als Container, binde
den Socket am selben Pfad ein, z. B. `-v /run/podman/podman.sock:/run/podman/podman.sock`.

### TCP mit TLS

Bietet der Podman-API-Dienst deiner Version kein TLS an, stelle einen TLS-Terminator mit Client-Zertifikaten vor den
Socket, zum Beispiel:

```sh
socat OPENSSL-LISTEN:2376,reuseaddr,fork,cert=server-cert.pem,key=server-key.pem,cafile=ca.pem,verify=1 \
  UNIX-CONNECT:/run/podman/podman.sock
```

In CON10ER wählst du dann „Podman → TCP mit TLS“ und gibst dieselben Daten wie bei Docker-TCP ein.

### Unterschiede zu Docker

- **Stacks:** `docker compose` spricht mit dem Podman-Socket (`DOCKER_HOST`); Compose v2 braucht Podman 4.1 oder neuer.
  `docker compose ps` zeigt veröffentlichte Ports mit Podman 4.9 nicht an, die Ports funktionieren trotzdem.
- **Image-Namen:** Kurze Namen wie `busybox:1.37` löst Podmans Docker-API zu `docker.io/library/…` auf.
- **Scans:** Der Scanner bindet den Podman-Socket ein (Socket-Umgebungen: der eingetragene Pfad, sonst
  `/run/podman/podman.sock`). Rootless Podman hinter Agent oder TCP braucht dafür einen rootful Socket.
- **Rootless:** Ports unter 1024 und Bind-Mounts außerhalb des Benutzerverzeichnisses brauchen eine Freigabe
  (`net.ipv4.ip_unprivileged_port_start`, Rechte auf den Pfad).
- **Host-Terminal:** nur über den Agenten.

## Docker Swarm {#swarm}

Seit M21 verwaltet CON10ER einen Swarm über **einen Manager-Node**. Die Docker-API eines Managers antwortet für den ganzen
Swarm; Worker-Nodes brauchen weder Agent noch Freigabe. Unter **Host hinzufügen** wählst du die Karte **Docker Swarm** und
darunter die Verbindung zum Manager:

| Verbindung | Hinweis |
|---|---|
| **Agent** | Agent auf einem Manager-Node starten (`docker node ls` zeigt ihn als Leader oder Reachable) |
| **Socket** | CON10ER läuft auf einem Manager-Node; Socket wie bei Docker einbinden |
| **TCP mit TLS** | dockerd eines Managers mit `--tlsverify`, Felder wie bei Docker-TCP |

Der Verbindungstest meldet „Swarm-Manager · N Nodes“; ein Docker-Host, der kein Manager ist, lässt sich nicht als Swarm
anlegen (`docker swarm init` oder einen Manager verbinden). Ist ein Docker-Host bereits Manager, weist der Test beim
Hinzufügen als Docker darauf hin; die Laufzeit wechselt nie von selbst.

Was es gibt: Nodes (Rolle, Zustand, Verfügbarkeit Active/Pause/Drain umschalten, CPUs und Speicher mit dem Anteil, den
laufende Tasks reservieren), Services (replicated/global, Replicas, Image, Ports, Update-Status mit Fortschritt,
Rollback, pausiert, „Task startet nicht“; skalieren, Image aktualisieren, zurückrollen, pausiertes Update fortsetzen,
Tasks neu starten, entfernen, Live-Logs aller Tasks), Stacks mit `docker stack deploy` (Label
`com.docker.stack.namespace`, Compose-Datei und Revision der Deploys aus CON10ER in der Tabelle `swarm_stacks`),
Overlay-Netzwerke, Configs und Secrets (Werte von Secrets kann niemand zurücklesen). Backups, Dateien, Scans und
Compose-Stacks bleiben Docker und Podman vorbehalten; die Seitenleiste zeigt sie im Swarm gedimmt mit „nur Docker“.

Stacks braucht die **docker-CLI** auf dem Server (im Server-Image enthalten, sonst `CON10ER_DOCKER_CLI`). Ohne sie
funktioniert alles andere, nur Deploy und Entfernen von Stacks antworten mit einem Hinweis. Registry-Zugangsdaten gehen
mit `--with-registry-auth` an die Nodes.

Rechte: `swarm:read` (sehen), `swarm:manage` (Services, Nodes, Configs, Secrets ändern), `stack:deploy` (Stacks deployen
und entfernen), `network:read`/`network:manage` (Overlay-Netzwerke), `container:logs` (Service-Logs). Alle Änderungen
stehen im Audit-Log (`swarm.*`). Ein Agent mit `CON10ER_AGENT_DENY_PRIVILEGED` lehnt Anlegen und Ändern von Services ab,
weil ein Service-Spec beliebige Host-Pfade einbinden kann.

## Assistent und MCP

Die Werkzeuge des Assistenten und des MCP-Servers laufen über dieselben Server-Pfade wie die Oberfläche und arbeiten
deshalb auf allen Laufzeiten gleich. `list_environments` liefert dazu `runtime`, `connection` und `features`.
Für Swarm gibt es eigene Werkzeuge: lesend `swarm_list_nodes`, `swarm_list_services`, `swarm_get_service`,
`swarm_service_logs`, `swarm_list_stacks`, `swarm_get_stack`; ändernd (mit Freigabe) `swarm_service_scale`,
`swarm_service_update_image`, `swarm_service_rollback`, `swarm_service_restart`, `swarm_node_availability`,
`swarm_stack_deploy` (Freigabe zeigt die Differenz zum letzten Deploy) und kritisch `swarm_service_remove`,
`swarm_stack_remove`.
