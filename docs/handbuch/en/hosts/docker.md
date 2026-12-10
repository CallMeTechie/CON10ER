---
title: Docker on this server
summary: The server CON10ER runs on is connected as the environment “local” – directly through the Docker socket, without an agent.
order: 10
runtimes: [docker]
related: [erste-schritte/installation, hosts/agent, hosts/labels, betrieb/konfiguration]
open_in: /hosts
open_in_label: Hosts
keywords: [local, docker socket, this server, environment, docker engine]
updated: 0.2.0
---

The normal case on a home server: CON10ER runs as a container and manages the Docker of the same server. In the list of hosts this environment is called `local` and has the kind **Local Docker socket**.

## How the connection works {#verbindung}

CON10ER talks to Docker through the socket `/var/run/docker.sock`, which the Compose file mounts into the container. There is no other connection and no open port. You can change the address with `CON10ER_DOCKER_HOST`, for example for rootless Docker.

## What the Hosts page shows {#ansicht}

- **Status:** online when Docker answers.
- **Load:** CPU, memory and disk of the server, refreshed every few seconds.
- **Resources:** number of running, paused and stopped containers.
- **Location and labels** to filter hosts, see [Location and labels](hb:hosts/labels).

[Open in CON10ER: Hosts](app:/hosts)

## Switch off the local host {#abschalten}

If CON10ER should only manage remote hosts, set `CON10ER_LOCAL_DOCKER=false` and remove the socket from the Compose file. That makes sense when the CON10ER server itself should not run applications.

> [!NOTE]
> The local environment has no host terminal. For a shell on the server use SSH or connect the server additionally through an agent.
