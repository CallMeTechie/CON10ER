---
title: Swarm
summary: Connect a Docker Swarm through one manager node – via agent, socket or TCP with TLS – and manage nodes, services and stacks.
order: 50
runtimes: [swarm]
related: [swarm/services, swarm/stacks, swarm/configs-und-secrets, hosts/agent, hosts/docker-tcp]
open_in: /hosts/new?type=swarm
open_in_label: Add host
keywords: [swarm, docker swarm, cluster, manager, worker, nodes, drain, pause, availability, docker swarm init, docker node ls]
updated: 0.4.0
questions: How do I connect a Docker Swarm? | Does every node need an agent? | How do I drain a node for maintenance?
---

Docker Swarm joins several Docker servers into a cluster. A **manager** decides where which containers run. The others are **workers** and run them. Every server in the swarm is called a **node**.

CON10ER talks to **one manager node**. It answers for the whole swarm: nodes, services, tasks, stacks, networks, configs and secrets. You do not need to install anything on the workers.

## Connect a swarm {#verbinden}

1. Open **Hosts** and click **Add host**. [Open in CON10ER: Add host](app:/hosts/new?type=swarm)
2. Pick the card **Docker Swarm**.
3. Under **Connection to the manager**, choose how CON10ER reaches the manager: **Agent**, **Socket** or **TCP with TLS**.
4. For socket and TCP, click **Test connection**. CON10ER then shows, for example, “Swarm manager · 3 nodes”.
5. On the right under **3 · Name and labels**, enter a name such as `swarm-fsn` and click **Add swarm**.

If the Docker host is not a manager, the test tells you so and CON10ER does not create the environment. If you have no swarm yet, set it up on the first machine:

```bash Terminal
docker swarm init --advertise-addr <IP>
# prints the command for more nodes:
docker swarm join-token worker
docker node ls
```

> [!TIP]
> With several managers, one is enough for CON10ER. If it fails, edit the environment and connect another manager.

## Through the agent {#agent}

The agent is the easiest way, also behind NAT or a firewall. It has to run on a **manager node**, because only managers know the whole swarm. CON10ER shows the command to start it after **Add swarm**, just like for a Docker host. More in [More hosts with the agent](hb:hosts/agent).

> [!WARNING]
> If you start the agent with `CON10ER_AGENT_DENY_PRIVILEGED=true`, you can neither create nor change services, not even scale them. A service can mount any folder of the machine. Reading, logs and node availability keep working.

## Socket on this server {#socket}

If CON10ER itself runs on a manager node, choose **Socket** and enter the Docker socket, usually `/var/run/docker.sock`. If CON10ER runs as a container, the socket must be mounted into the container under the same path.

## TCP with TLS {#tcp}

The Docker daemon of a manager listens on TCP and only accepts clients with a certificate. The fields are the same as for Docker: host, port (default 2376), `ca.pem`, `cert.pem` and `key.pem`. How to create the certificates is described in [Docker TCP with TLS](hb:hosts/docker-tcp).

## The sidebar on a swarm {#seitenleiste}

When you pick a swarm in the **Environment** switcher at the top, the sidebar shows the pages of the swarm: **Dashboard**, **Services**, **Stacks**, **Nodes**, **Hosts**, **Networks** and **Configs & secrets**. The badge **Swarm** appears next to the name.

The lower part stays the same. **Backups** and **Vulnerabilities** are faded there and marked “Docker only”: in 0.2.0 both exist only for Docker and Podman environments. Switch back to a Docker host or to **All environments** to see containers, images and volumes again.

## Nodes and availability {#nodes}

Under **Nodes** you see every node with its role (manager or worker, the leader is marked), state, CPUs, memory and running tasks. The node CON10ER is connected to carries the tag “connected”.

You switch the **availability** right in the table:

| Availability | What happens |
|---|---|
| **Active** | The node accepts new tasks. |
| **Pause** | No new tasks; running ones stay. |
| **Drain** | The swarm moves all running tasks to other nodes, for example before maintenance. |

Before **Drain**, CON10ER asks if tasks still run on the node. Services with a single replica are briefly unavailable while they move. After the maintenance, set the node back to **Active**.

The bars “CPU reserved” and “RAM reserved” on the **Services** page show how much the running tasks reserve with `resources.reservations`. The swarm API does not report the actual load of a node.

You add new nodes on the machine itself with `docker swarm join` and remove them with `docker swarm leave`. On purpose, neither is possible from CON10ER.

## Permissions {#rechte}

| Permission | For |
|---|---|
| `swarm:read` | See nodes, services, tasks, stacks, configs and secrets (without values) |
| `swarm:manage` | Create, scale, update, roll back and remove services, node availability, configs and secrets |
| `stack:deploy` | Deploy and remove stacks |
| `network:read`, `network:manage` | See, create and remove overlay networks |
| `container:logs` | Read the logs of services |

All permissions can also be granted for single environments only. Every change is written to the audit log, for example `swarm.service.scale` or `swarm.node.availability`.

## Domains in a swarm {#domains}

From 0.4 on swarm services get domains: CON10ER Edge reaches them through the agent on the manager, the GateControl gateway runs as a container on the manager. Both need overlay networks that are **attachable**. The hosts list shows networks without it as a hint. More in [Platforms and entrance](hb:hosts/plattformen#swarm).

## What a swarm lacks {#grenzen}

- Backups, files and vulnerability scans exist only in Docker and Podman environments in 0.2.0.
- Compose stacks with `docker compose` do not exist on a swarm. There you deploy stacks with `docker stack deploy`, see [Stacks on a swarm](hb:swarm/stacks).
- An update cannot be halted through the Docker API. An update the swarm paused by itself is continued with **Resume update**.

> [!NOTE]
> The AI assistant and the MCP server have their own tools for the swarm, such as `swarm_list_services` or `swarm_service_scale`. Tools that change something only run after your approval, as always.
