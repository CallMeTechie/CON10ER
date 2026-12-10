---
title: Docker auf diesem Server
summary: Der Server, auf dem CON10ER läuft, ist als Umgebung „local“ eingebunden – direkt über den Docker-Socket, ohne Agent.
order: 10
runtimes: [docker]
related: [erste-schritte/installation, hosts/agent, hosts/labels, betrieb/konfiguration]
open_in: /hosts
open_in_label: Hosts
keywords: [lokal, local, docker socket, dieser server, umgebung, docker engine]
updated: 0.2.0
---

Der Normalfall auf dem Homeserver: CON10ER läuft als Container und verwaltet den Docker desselben Servers. In der Liste der Hosts heißt diese Umgebung `local` und hat die Art **Lokaler Docker-Socket**.

## So ist die Verbindung aufgebaut {#verbindung}

CON10ER spricht mit Docker über den Socket `/var/run/docker.sock`, den die Compose-Datei in den Container einbindet. Es gibt keine weitere Verbindung und keinen offenen Port. Die Adresse lässt sich mit `CON10ER_DOCKER_HOST` ändern, etwa für Rootless Docker.

## Was du auf der Hosts-Seite siehst {#ansicht}

- **Status:** online, wenn Docker antwortet.
- **Auslastung:** CPU, Arbeitsspeicher und Speicherplatz des Servers, alle paar Sekunden aktualisiert.
- **Ressourcen:** Anzahl der laufenden, pausierten und gestoppten Container.
- **Standort und Labels**, mit denen du Hosts filterst, siehe [Standort und Labels](hb:hosts/labels).

[In CON10ER öffnen: Hosts](app:/hosts)

## Den lokalen Host abschalten {#abschalten}

Soll CON10ER nur entfernte Hosts verwalten, setze `CON10ER_LOCAL_DOCKER=false` und entferne den Socket aus der Compose-Datei. Das ist sinnvoll, wenn der CON10ER-Server selbst keine Anwendungen tragen soll.

> [!HINWEIS]
> Die lokale Umgebung hat kein Host-Terminal. Für eine Shell auf dem Server nutzt du SSH oder bindest den Server zusätzlich über einen Agenten an.
