---
title: Swarm
summary: Verbinde einen Docker Swarm über einen Manager-Node – per Agent, Socket oder TCP mit TLS – und verwalte Nodes, Services und Stacks.
order: 50
runtimes: [swarm]
related: [swarm/services, swarm/stacks, swarm/configs-und-secrets, hosts/agent, hosts/docker-tcp]
open_in: /hosts/new?type=swarm
open_in_label: Host hinzufügen
keywords: [swarm, docker swarm, cluster, manager, worker, nodes, drain, pause, verfügbarkeit, docker swarm init, docker node ls]
updated: 0.4.0
questions: Wie verbinde ich einen Docker Swarm? | Muss auf jedem Node ein Agent laufen? | Wie leere ich einen Node für eine Wartung?
---

Docker Swarm verbindet mehrere Docker-Server zu einem Cluster. Ein Server ist **Manager** und plant, wo welche Container laufen. Die übrigen sind **Worker** und führen sie aus. Jeder Server im Swarm heißt **Node**.

CON10ER spricht mit **einem Manager-Node**. Der beantwortet alles für den ganzen Swarm: Nodes, Services, Tasks, Stacks, Netzwerke, Configs und Secrets. Auf den Workern brauchst du nichts zu installieren.

## Swarm verbinden {#verbinden}

1. Öffne **Hosts** und klicke auf **Host hinzufügen**. [In CON10ER öffnen: Host hinzufügen](app:/hosts/new?type=swarm)
2. Wähle die Karte **Docker Swarm**.
3. Wähle unter **Verbindung zum Manager**, wie CON10ER den Manager erreicht: **Agent**, **Socket** oder **TCP mit TLS**.
4. Bei Socket und TCP klickst du auf **Verbindung testen**. CON10ER zeigt dann zum Beispiel „Swarm-Manager · 3 Nodes“.
5. Trage rechts unter **3 · Name und Labels** einen Namen ein, zum Beispiel `swarm-fsn`, und klicke auf **Swarm hinzufügen**.

Ist der Docker-Host kein Manager, sagt dir der Test das und CON10ER legt die Umgebung nicht an. Hast du noch keinen Swarm, richtest du ihn auf dem ersten Rechner ein:

```bash Terminal
docker swarm init --advertise-addr <IP>
# zeigt den Befehl für weitere Nodes:
docker swarm join-token worker
docker node ls
```

> [!TIPP]
> Hast du mehrere Manager, reicht einer für CON10ER. Fällt er aus, bearbeitest du die Umgebung und verbindest einen anderen Manager.

## Über den Agenten {#agent}

Der Agent ist der einfachste Weg, auch hinter NAT oder Firewall. Er muss auf einem **Manager-Node** laufen, denn nur Manager kennen den ganzen Swarm. Den Befehl zum Starten zeigt CON10ER nach **Swarm hinzufügen**, genau wie bei einem Docker-Host. Mehr dazu unter [Weitere Hosts mit dem Agenten](hb:hosts/agent).

> [!ACHTUNG]
> Startest du den Agenten mit `CON10ER_AGENT_DENY_PRIVILEGED=true`, kannst du Services weder anlegen noch ändern, auch nicht skalieren. Ein Service kann nämlich beliebige Ordner des Rechners einbinden. Lesen, Logs und Node-Verfügbarkeit funktionieren weiter.

## Socket auf diesem Server {#socket}

Läuft CON10ER selbst auf einem Manager-Node, wählst du **Socket** und trägst den Docker-Socket ein, meist `/var/run/docker.sock`. Läuft CON10ER als Container, muss der Socket im Container unter demselben Pfad eingebunden sein.

## TCP mit TLS {#tcp}

Der Docker-Daemon eines Managers lauscht auf TCP und nimmt nur Clients mit Zertifikat an. Die Felder sind dieselben wie bei Docker: Host, Port (Standard 2376), `ca.pem`, `cert.pem` und `key.pem`. Wie du die Zertifikate erzeugst, steht unter [Docker-TCP mit TLS](hb:hosts/docker-tcp).

## Die Seitenleiste im Swarm {#seitenleiste}

Wählst du oben im Umschalter **Umgebung** einen Swarm, zeigt die Seitenleiste die Seiten des Swarms: **Dashboard**, **Services**, **Stacks**, **Nodes**, **Hosts**, **Netzwerke** und **Configs & Secrets**. Neben dem Namen steht das Badge **Swarm**.

Der untere Teil bleibt gleich. **Backups** und **Schwachstellen** sind dort blass und tragen den Hinweis „nur Docker“: Beides gibt es in 0.2.0 nur für Docker- und Podman-Umgebungen. Wechselst du zurück auf einen Docker-Host oder auf **Alle Umgebungen**, siehst du wieder Container, Images und Volumes.

## Nodes und Verfügbarkeit {#nodes}

Unter **Nodes** siehst du jeden Node mit Rolle (Manager oder Worker, der Leader ist markiert), Zustand, CPUs, Arbeitsspeicher und laufenden Tasks. Der Node, mit dem CON10ER verbunden ist, trägt das Schild „verbunden“.

Die **Verfügbarkeit** schaltest du direkt in der Tabelle um:

| Verfügbarkeit | Was passiert |
|---|---|
| **Active** | Der Node nimmt neue Tasks an. |
| **Pause** | Keine neuen Tasks, die laufenden bleiben. |
| **Drain** | Der Swarm verschiebt alle laufenden Tasks auf andere Nodes, zum Beispiel vor einer Wartung. |

Vor **Drain** fragt CON10ER nach, wenn auf dem Node noch Tasks laufen. Services mit nur einem Replica sind beim Umzug kurz nicht erreichbar. Nach der Wartung stellst du den Node wieder auf **Active**.

Die Balken „CPU reserviert“ und „RAM reserviert“ auf der Seite **Services** zeigen, wie viel die laufenden Tasks mit `resources.reservations` für sich reservieren. Die tatsächliche Last eines Nodes liefert die Swarm-API nicht.

Neue Nodes fügst du auf dem Rechner selbst mit `docker swarm join` hinzu, entfernt werden sie mit `docker swarm leave`. Beides geht bewusst nicht aus CON10ER.

## Rechte {#rechte}

| Recht | Wofür |
|---|---|
| `swarm:read` | Nodes, Services, Tasks, Stacks, Configs und Secrets sehen (ohne Werte) |
| `swarm:manage` | Services anlegen, skalieren, aktualisieren, zurückrollen und entfernen, Verfügbarkeit von Nodes, Configs und Secrets |
| `stack:deploy` | Stacks deployen und entfernen |
| `network:read`, `network:manage` | Overlay-Netzwerke sehen, anlegen und entfernen |
| `container:logs` | Logs der Services lesen |

Alle Rechte lassen sich auch nur für einzelne Umgebungen vergeben. Jede Änderung steht im Audit-Log, zum Beispiel `swarm.service.scale` oder `swarm.node.availability`.

## Domains im Swarm {#domains}

Ab 0.4 bekommen Swarm-Dienste Domains: CON10ER Edge erreicht sie über den Agenten auf dem Manager, das GateControl-Gateway läuft als Container auf dem Manager. Beides braucht Overlay-Netze, die **attachable** sind. Netze, bei denen das fehlt, zeigt die Hosts-Liste als Hinweis. Mehr unter [Plattformen und Eingang](hb:hosts/plattformen#swarm).

## Was im Swarm fehlt {#grenzen}

- Backups, Dateien und Schwachstellen-Scans gibt es in 0.2.0 nur in Docker- und Podman-Umgebungen.
- Compose-Stacks mit `docker compose` gibt es im Swarm nicht. Dort deployst du Stacks mit `docker stack deploy`, siehe [Stacks im Swarm](hb:swarm/stacks).
- Ein Update lässt sich über die Docker-API nicht anhalten. Ein Update, das der Swarm selbst pausiert hat, setzt du mit **Update fortsetzen** fort.

> [!HINWEIS]
> Der KI-Assistent und der MCP-Server haben eigene Werkzeuge für den Swarm, etwa `swarm_list_services` oder `swarm_service_scale`. Ändernde Werkzeuge laufen wie immer erst nach deiner Freigabe.
