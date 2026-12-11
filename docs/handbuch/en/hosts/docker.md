---
title: This server (local)
summary: The server CON10ER runs on is already connected as the environment “local” – directly through the Docker socket, without an agent. The normal case on a home server.
order: 10
runtimes: [docker]
related: [erste-schritte/installation, hosts/agent, hosts/podman, hosts/docker-tcp, hosts/labels, betrieb/konfiguration]
open_in: /hosts
open_in_label: Hosts
keywords: [local, docker socket, this server, environment, docker engine, home server, add host, connection type]
updated: 0.2.0
questions: Do I have to add my server as a host first? | Which connection type should I choose?
---

The normal case on a home server: CON10ER runs as a container and manages the Docker of the same server. You do **not** need to add this server. It is there right after the installation.

In the list of hosts this environment is called `local`. Its card carries the note **this server**, and the connection reads **Local Docker socket**.

> [!TIP]
> If you only have one server, you're already done here. You only need more hosts when CON10ER should manage other servers as well.

## How the connection works {#verbindung}

CON10ER talks to Docker through the socket `/var/run/docker.sock`, which the Compose file mounts into the container. There is no other connection and no open port. You can change the address with `CON10ER_DOCKER_HOST`, for example for rootless Docker.

The environment `local` is always there. You can rename it and give it labels, but you can't delete it in the interface.

## What the Hosts page shows {#ansicht}

- **Status:** online when Docker answers.
- **Load:** CPU, memory and disk of the server, refreshed every few seconds.
- **Resources:** number of running, paused and stopped containers.
- **Runtime:** a coloured badge such as **Docker** or **Podman**. The **List** view also shows the connection and the engine version.
- **Location and labels** to filter hosts, see [Location and labels](hb:hosts/labels).

[Open in CON10ER: Hosts](app:/hosts)

## Add more hosts {#weitere-hosts}

You connect further servers under **Hosts → Add host**. There you first choose the **connection type**:

| Card | When | More |
|---|---|---|
| **Agent** (recommended) | More servers with Docker or Podman, also behind NAT or a firewall | [Agent](hb:hosts/agent) |
| **Docker TCP with TLS** | Existing hosts with an exposed Docker API, without an agent | [Docker TCP](hb:hosts/docker-tcp) |
| **Podman** | Podman through the agent, the socket on this server or TCP | [Podman](hb:hosts/podman) |
| **Docker Swarm** | A swarm through one manager node: agent, socket or TCP with TLS | [Swarm](hb:hosts/swarm) |
| **Kubernetes** | coming soon | [Kubernetes](hb:hosts/kubernetes) |

The card **Kubernetes** is already visible, but still locked and marked “Coming soon”.

[Open in CON10ER: Add host](app:/hosts/new)

## Switch off the local host {#abschalten}

If CON10ER should only manage remote hosts, set `CON10ER_LOCAL_DOCKER=false` and remove the socket from the Compose file. That makes sense when the CON10ER server itself should not run applications.

> [!NOTE]
> The local environment has no host terminal. For a shell on the server use SSH or connect the server additionally through an agent.
