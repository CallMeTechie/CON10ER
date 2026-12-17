---
title: Plattformen und Eingang
summary: Domains auf allen Host-Arten – Docker, Podman (rootful und rootless), Swarm und Kubernetes. Wie CON10ER Edge und das GateControl-Gateway jede Plattform erreichen und was du dafür einrichten musst.
order: 65
runtimes: [docker, podman, swarm, kubernetes]
related: [domains/eingang, domains/edge, domains/routen, hosts/agent, hosts/podman, hosts/swarm, hosts/kubernetes]
open_in: /hosts
open_in_label: Hosts
keywords: [plattformen, eingang, edge, swarm, overlay, attachable, kubernetes, con10er-system, networkpolicy, port-forward, podman, rootless, rootful, docker-tcp, agent]
updated: 0.4.0
questions: Warum hat mein Host keinen Eingang? | Wie bekommt ein Swarm-Dienst eine Domain? | Wie bekommt ein Kubernetes-Service eine Domain? | Was bedeutet „Netz nicht attachable“? | Geht CON10ER Edge mit rootless Podman?
---

Seit 0.4 gibt es Domains auf allen Host-Arten. Eine Route sagt immer dasselbe: Hostname (optional mit Pfad) oder TCP-Port → Projekt, Dienst und Port. Wie der Eingang den Dienst erreicht, hängt von der Plattform des Hosts ab. Die Liste unter **Hosts** zeigt das in der Spalte **Eingang**, Hinweise stehen in der Spalte **Status** und in den Karten darunter. [In CON10ER öffnen: Hosts](app:/hosts)

> [!TIPP]
> Stell die Hosts-Seite auf **Liste**. Dann siehst du die Tabelle **Hosts und Eingang** mit Laufzeit, Mandant, Eingang und Status jedes Hosts.

## Überblick {#ueberblick}

| Plattform | Projekt in der Route | CON10ER Edge | GateControl-Gateway |
|---|---|---|---|
| Docker | Compose-Projekt | direkt (dieser Server) oder über den Agenten | Container auf dem Host |
| Podman rootful | Compose-Projekt | direkt (Socket auf diesem Server) oder über den Agenten | Container auf dem Host |
| Podman rootless | Compose-Projekt | über den Agenten | Container auf dem Host |
| Swarm | Stack | über den Agenten auf einem Manager | Container auf dem Manager |
| Kubernetes | Namespace | über den Edge-Agenten im Cluster | noch nicht |
| Docker-TCP ohne Agent | – | kein Eingang, Agent nötig | Container auf dem Host |

Die Spalte **Eingang** zeigt dazu „Edge direkt“, „Edge über Agent“, „Edge über Agent auf Manager“ oder „Edge über Agent-Deployment“. Steht dort „für Domains Agent nötig“, erreicht der Eingang den Host nicht; die Spalte **Status** sagt dann „kein Eingang“.

## Docker und Podman {#docker-podman}

Auf Docker- und Podman-Hosts erreicht CON10ER Edge die Container im Projektnetz: auf diesem Server direkt, auf anderen Hosts über die bestehende Agent-Verbindung. Podman ist offiziell unterstützt, getestet mit **Podman 4.9** über die Docker-kompatible API.

- **Rootful** (`/run/podman/podman.sock`): wie Docker. Als Socket auf diesem Server leitet Edge direkt weiter.
- **Rootless** (`$XDG_RUNTIME_DIR/podman/podman.sock`): Die Container-Adressen liegen im Netz-Namespace deines Benutzers. Von außen erreicht sie niemand, auch CON10ER nicht. Installier deshalb den Agenten als Podman-Container **dieses Benutzers** im Netz `podman`. Die Spalte **Laufzeit** zeigt „rootless“; ein rootless Socket auf diesem Server bekommt „für Domains Agent nötig“.

```bash Terminal
podman run -d --name con10er-agent --restart unless-stopped --network podman \
  -v $XDG_RUNTIME_DIR/podman/podman.sock:/var/run/docker.sock \
  -v con10er-agent:/var/lib/con10er-agent \
  --read-only --security-opt no-new-privileges:true --security-opt label=disable \
  -e CON10ER_SERVER_URL=https://con10er.example.com \
  -e CON10ER_ENROLL_TOKEN=<token> \
  -e CON10ER_CA_FINGERPRINT=<fingerprint> \
  ghcr.io/callmetechie/con10er-agent:0.4.0
```

> [!HINWEIS]
> `--network podman` ist wichtig: Ohne diese Angabe startet rootless Podman den Agenten in einem eigenen Netz (slirp4netns), aus dem er die Projektnetze nicht erreicht.

Mehr zur Anbindung steht unter [Podman](hb:hosts/podman).

## Swarm {#swarm}

Bei einem Swarm verbindet CON10ER einen **Manager**, am besten über den Agenten. Für eine Route trägst du als Projekt den **Stack** ein und als Dienst den Dienst im Stack, zum Beispiel Stack `kasse`, Dienst `web`, Port `80`.

- **CON10ER Edge** fragt den Agenten auf dem Manager. Der Agent sucht einen laufenden Task des Dienstes, tritt mit seinem Container dem Overlay-Netz bei und verbindet sich mit dem Task. Mehrere Tasks verteilt er zufällig.
- **GateControl** bekommt ein Gateway als Container auf dem Manager. Es tritt denselben Overlay-Netzen bei und erreicht den Dienst als `<stack>_<dienst>.<netz>`.

Beides geht nur in Overlay-Netzen, die **attachable** sind. `docker stack deploy` legt Netze ohne diese Angabe an. Die Hosts-Seite zeigt dann „1 Netz nicht attachable“ und die Karte des Swarms nennt das Netz. Ergänze im Compose des Stacks:

```yaml docker-compose.yml
networks:
  default: { driver: overlay, attachable: true }
  kasse_net: { driver: overlay, attachable: true }
```

Danach deployst du den Stack neu. Ein bestehendes Netz ändert Docker nicht nachträglich: Entferne den Stack vorher oder gib dem Netz einen neuen Namen. Der Assistent kann die Änderung als Plan vorbereiten.

Ist der Manager nur per Socket auf diesem Server angebunden, leitet Edge direkt weiter, wenn CON10ER selbst als Container auf dem Manager läuft. Sonst erreicht CON10ER die Overlay-Netze nicht und braucht den Agenten.

## Kubernetes {#kubernetes}

Für eine Route auf einem Cluster trägst du als Projekt den **Namespace** ein, als Dienst den **Service** und als Port den Port des Service. Auf der Seite **Services & Ingress** gibt es dafür bei jedem Service **Domain zuweisen** und die Spalte **Domains**.

Mit der ersten Route richtet CON10ER Edge im Namespace `con10er-system` den **Edge-Agenten** ein:

- **Deployment** `con10er-agent` mit dem Agent-Image im Modus `kube-proxy`, ohne Rechte im Cluster (kein Dienstkonto-Token, nur lesbares Dateisystem, ohne root),
- **Secret** `con10er-agent` mit einem Schlüssel, den nur CON10ER kennt,
- **NetworkPolicy** `con10er-agent`: Der Agent darf nur das Cluster-DNS und die Pods hinter den Services mit Route erreichen, auf deren Ports. Eingehend ist alles gesperrt.

CON10ER Edge erreicht den Agenten über einen **Port-Forward der Kubernetes-API** auf Port 8443. Der Agent hört nur auf `127.0.0.1` im Pod und verbindet sich mit `<service>.<namespace>.svc`, zum Beispiel `dms.kanzlei.svc:8080`. Die Karte des Clusters auf der Hosts-Seite zeigt Deployment, bereite Pods, NetworkPolicy und ein Ziel als Beispiel.

Dafür braucht das Dienstkonto von CON10ER im Namespace `con10er-system` zusätzliche Rechte. Die Datei **con10er-rbac.yaml** von **Host hinzufügen** enthält sie ab 0.4 (Namespace `con10er-system`, Role und RoleBinding `con10er-edge`). Hast du sie vorher angewendet, lade sie neu herunter und wende sie erneut an. Siehe [Kubernetes](hb:hosts/kubernetes#rechte).

> [!ACHTUNG]
> Die NetworkPolicy wirkt nur, wenn dein Netz-Plugin NetworkPolicies durchsetzt (z. B. k3s, Calico, Cilium). Ohne das schützt zusätzlich der Schlüssel: Ohne ihn nimmt der Agent keine Verbindung an.

Das **GateControl-Gateway** gibt es für Kubernetes noch nicht. Es verbindet sich nur mit Adressen in den Netzen seiner eigenen Schnittstellen; Service-Adressen eines Clusters liegen außerhalb. Nutze für Kubernetes deshalb CON10ER Edge als Eingang.

Das Image des Edge-Agenten ist das Agent-Image dieser Version. Mit `CON10ER_EDGE_KUBE_AGENT_IMAGE` gibst du ein anderes vor, etwa aus einer eigenen Registry.

## Docker-TCP ohne Agent {#docker-tcp}

Hosts, die nur per Docker-TCP mit TLS angebunden sind, kann CON10ER Edge nicht erreichen: Auf dem Host läuft nichts, das in die Projektnetze weiterleiten könnte. Installier den Agenten, dann geht der Verkehr über ihn. Den Befehl zeigt **Host hinzufügen** › **Über den Agenten**. Das GateControl-Gateway läuft dagegen auch auf solchen Hosts.

## Fehlersuche {#fehlersuche}

| Meldung | Ursache | Abhilfe |
|---|---|---|
| für Domains Agent nötig | Docker-TCP ohne Agent oder rootless Socket auf diesem Server | Agenten installieren (rootless: als Container des Benutzers mit `--network podman`) |
| Agent aktualisieren | Der Agent kennt den Proxy-Stream bzw. Swarm noch nicht | Agent auf 0.4 aktualisieren, siehe [Weitere Hosts mit dem Agenten](hb:hosts/agent) |
| 1 Netz nicht attachable | Overlay-Netz eines Stacks ohne `attachable: true` | Compose ändern, Stack neu deployen |
| Service … hat keinen Selector | Service ohne Pods dahinter (z. B. ExternalName) | Service mit Selector verwenden |
| Agent startet | Pod des Edge-Agenten noch nicht bereit | Ereignisse des Deployments `con10er-agent` in `con10er-system` ansehen (Image erreichbar?) |
| Fehler am Cluster | Rechte in `con10er-system` fehlen | con10er-rbac.yaml von 0.4 anwenden |

Der Assistent beantwortet Fragen wie „Warum hat build-vm keinen Eingang?“ mit dem Werkzeug `host_platforms`.
