---
title: Dieser Server (lokal)
summary: Der Server, auf dem CON10ER läuft, ist als Umgebung „local“ schon eingebunden – direkt über den Docker-Socket, ohne Agent. Der Normalfall auf dem Homeserver.
order: 10
runtimes: [docker]
related: [erste-schritte/installation, hosts/agent, hosts/podman, hosts/docker-tcp, hosts/labels, betrieb/konfiguration]
open_in: /hosts
open_in_label: Hosts
keywords: [lokal, local, docker socket, dieser server, umgebung, docker engine, homeserver, host hinzufügen, verbindungsart]
updated: 0.2.0
questions: Muss ich meinen Server erst als Host hinzufügen? | Welche Verbindungsart soll ich wählen?
---

Der Normalfall auf dem Homeserver: CON10ER läuft als Container und verwaltet den Docker desselben Servers. Diesen Server musst du **nicht** hinzufügen. Er ist nach der Installation sofort da.

In der Liste der Hosts heißt diese Umgebung `local`. Ihre Karte trägt den Zusatz **dieser Server**, als Verbindung steht **Lokaler Docker-Socket** da.

> [!TIPP]
> Hast du nur einen Server, bist du hier schon fertig. Weitere Hosts brauchst du erst, wenn CON10ER noch andere Server verwalten soll.

## So ist die Verbindung aufgebaut {#verbindung}

CON10ER spricht mit Docker über den Socket `/var/run/docker.sock`, den die Compose-Datei in den Container einbindet. Es gibt keine weitere Verbindung und keinen offenen Port. Die Adresse lässt sich mit `CON10ER_DOCKER_HOST` ändern, etwa für Rootless Docker.

Die Umgebung `local` ist immer da. Du kannst sie umbenennen und ihr Labels geben, aber nicht über die Oberfläche löschen.

## Was du auf der Hosts-Seite siehst {#ansicht}

- **Status:** online, wenn Docker antwortet.
- **Auslastung:** CPU, Arbeitsspeicher und Speicherplatz des Servers, alle paar Sekunden aktualisiert.
- **Ressourcen:** Anzahl der laufenden, pausierten und gestoppten Container.
- **Laufzeit:** ein farbiges Badge wie **Docker** oder **Podman**. In der Ansicht **Liste** siehst du dazu Verbindung und Engine-Version.
- **Standort und Labels**, mit denen du Hosts filterst, siehe [Standort und Labels](hb:hosts/labels).

[In CON10ER öffnen: Hosts](app:/hosts)

## Weitere Hosts hinzufügen {#weitere-hosts}

Weitere Server bindest du unter **Hosts → Host hinzufügen** an. Dort wählst du zuerst die **Verbindungsart**:

| Karte | Wann | Mehr dazu |
|---|---|---|
| **Agent** (empfohlen) | Weitere Server mit Docker oder Podman, auch hinter NAT oder Firewall | [Agent](hb:hosts/agent) |
| **Docker-TCP mit TLS** | Bestandshosts mit freigegebener Docker-API, ohne Agent | [Docker-TCP](hb:hosts/docker-tcp) |
| **Podman** | Podman über den Agenten, den Socket auf diesem Server oder TCP | [Podman](hb:hosts/podman) |
| **Docker Swarm** | Ein Swarm über einen Manager-Node: Agent, Socket oder TCP mit TLS | [Swarm](hb:hosts/swarm) |
| **Kubernetes** | folgt in Kürze | [Kubernetes](hb:hosts/kubernetes) |

Die Karte **Kubernetes** ist schon zu sehen, aber noch gesperrt und mit „Folgt in Kürze“ markiert.

[In CON10ER öffnen: Host hinzufügen](app:/hosts/new)

## Den lokalen Host abschalten {#abschalten}

Soll CON10ER nur entfernte Hosts verwalten, setze `CON10ER_LOCAL_DOCKER=false` und entferne den Socket aus der Compose-Datei. Das ist sinnvoll, wenn der CON10ER-Server selbst keine Anwendungen tragen soll.

> [!HINWEIS]
> Die lokale Umgebung hat kein Host-Terminal. Für eine Shell auf dem Server nutzt du SSH oder bindest den Server zusätzlich über einen Agenten an.
