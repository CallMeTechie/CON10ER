---
title: Platforms and entrance
summary: Domains on every kind of host – Docker, Podman (rootful and rootless), Swarm and Kubernetes. How CON10ER Edge and the GateControl gateway reach each platform and what you set up for it.
order: 65
runtimes: [docker, podman, swarm, kubernetes]
related: [domains/eingang, domains/edge, domains/routen, hosts/agent, hosts/podman, hosts/swarm, hosts/kubernetes]
open_in: /hosts
open_in_label: Hosts
keywords: [platforms, entrance, edge, swarm, overlay, attachable, kubernetes, con10er-system, networkpolicy, port forward, podman, rootless, rootful, docker tcp, agent]
updated: 0.4.0
questions: Why has my host no entrance? | How does a swarm service get a domain? | How does a Kubernetes service get a domain? | What does "network not attachable" mean? | Does CON10ER Edge work with rootless Podman?
---

Since 0.4 there are domains on every kind of host. A route always says the same: host name (optionally with a path) or TCP port → project, service and port. How the entrance reaches the service depends on the platform of the host. The list under **Hosts** shows this in the column **Entrance**; hints are in the column **Status** and in the cards below. [Open in CON10ER: Hosts](app:/hosts)

> [!TIP]
> Switch the hosts page to **List**. You then see the table **Hosts and entrance** with runtime, tenant, entrance and status of every host.

## Overview {#ueberblick}

| Platform | Project in the route | CON10ER Edge | GateControl gateway |
|---|---|---|---|
| Docker | Compose project | directly (this server) or through the agent | container on the host |
| Podman rootful | Compose project | directly (socket on this server) or through the agent | container on the host |
| Podman rootless | Compose project | through the agent | container on the host |
| Swarm | stack | through the agent on a manager | container on the manager |
| Kubernetes | namespace | through the Edge agent in the cluster | not yet |
| Docker TCP without agent | – | no entrance, agent needed | container on the host |

The column **Entrance** shows "Edge direct", "Edge through agent", "Edge through agent on manager" or "Edge through agent deployment". If it says "agent needed for domains", the entrance does not reach the host; the column **Status** then says "no entrance".

## Docker and Podman {#docker-podman}

On Docker and Podman hosts CON10ER Edge reaches the containers in the project network: on this server directly, on other hosts through the existing agent connection. Podman is officially supported, tested with **Podman 4.9** through the Docker-compatible API.

- **Rootful** (`/run/podman/podman.sock`): like Docker. As a socket on this server Edge forwards directly.
- **Rootless** (`$XDG_RUNTIME_DIR/podman/podman.sock`): the container addresses live in the network namespace of your user. Nobody reaches them from outside, CON10ER neither. So install the agent as a Podman container **of this user** in the network `podman`. The column **Runtime** shows "rootless"; a rootless socket on this server gets "agent needed for domains".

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

> [!NOTE]
> `--network podman` matters: without it rootless Podman starts the agent in a network of its own (slirp4netns), from which it does not reach the project networks.

More on connecting Podman is in [Podman](hb:hosts/podman).

## Swarm {#swarm}

For a swarm CON10ER connects a **manager**, preferably through the agent. In a route you enter the **stack** as project and the service of the stack as service, for example stack `kasse`, service `web`, port `80`.

- **CON10ER Edge** asks the agent on the manager. The agent looks for a running task of the service, joins the overlay network with its container and connects to the task. Several tasks are spread at random.
- **GateControl** gets a gateway as a container on the manager. It joins the same overlay networks and reaches the service as `<stack>_<service>.<network>`.

Both only work in overlay networks that are **attachable**. `docker stack deploy` creates networks without this option. The hosts page then shows "1 network not attachable" and the card of the swarm names the network. Add to the compose file of the stack:

```yaml docker-compose.yml
networks:
  default: { driver: overlay, attachable: true }
  kasse_net: { driver: overlay, attachable: true }
```

Then deploy the stack again. Docker does not change an existing network afterwards: remove the stack first or give the network a new name. The assistant can prepare the change as a plan.

If the manager is connected as a socket on this server only, Edge forwards directly when CON10ER itself runs as a container on the manager. Otherwise CON10ER does not reach the overlay networks and needs the agent.

## Kubernetes {#kubernetes}

For a route on a cluster you enter the **namespace** as project, the **service** as service and the port of the service as port. The page **Services & Ingress** offers **Assign domain** on every service and the column **Domains**.

With the first route CON10ER Edge sets up the **Edge agent** in the namespace `con10er-system`:

- **Deployment** `con10er-agent` with the agent image in the mode `kube-proxy`, without rights in the cluster (no service account token, read-only file system, not root),
- **Secret** `con10er-agent` with a key only CON10ER knows,
- **NetworkPolicy** `con10er-agent`: the agent may only reach the cluster DNS and the pods behind the services with a route, on their ports. Everything incoming is blocked.

CON10ER Edge reaches the agent through a **port forward of the Kubernetes API** on port 8443. The agent listens on `127.0.0.1` in the pod only and connects to `<service>.<namespace>.svc`, for example `dms.kanzlei.svc:8080`. The card of the cluster on the hosts page shows deployment, ready pods, NetworkPolicy and a target as an example.

For this the service account of CON10ER needs additional rights in the namespace `con10er-system`. The file **con10er-rbac.yaml** from **Add host** contains them from 0.4 on (namespace `con10er-system`, role and role binding `con10er-edge`). If you applied it before, download and apply it again. See [Kubernetes](hb:hosts/kubernetes#rechte).

> [!WARNING]
> The NetworkPolicy only takes effect if your network plugin enforces network policies (e.g. k3s, Calico, Cilium). Without that the key protects as well: without it the agent accepts no connection.

The **GateControl gateway** does not exist for Kubernetes yet. It only connects to addresses in the networks of its own interfaces; the service addresses of a cluster are outside of them. So use CON10ER Edge as the entrance for Kubernetes.

The image of the Edge agent is the agent image of this version. `CON10ER_EDGE_KUBE_AGENT_IMAGE` sets another one, for example from your own registry.

## Docker TCP without agent {#docker-tcp}

Hosts connected through Docker TCP with TLS only cannot be reached by CON10ER Edge: nothing runs on the host that could forward into the project networks. Install the agent, then traffic goes through it. **Add host** › **Through the agent** shows the command. The GateControl gateway, however, also runs on such hosts.

## Troubleshooting {#fehlersuche}

| Message | Cause | Fix |
|---|---|---|
| agent needed for domains | Docker TCP without agent or a rootless socket on this server | install the agent (rootless: as a container of the user with `--network podman`) |
| Update agent | The agent does not know the proxy stream or swarm yet | update the agent to 0.4, see [More hosts with the agent](hb:hosts/agent) |
| 1 network not attachable | overlay network of a stack without `attachable: true` | change the compose file, deploy the stack again |
| Service … has no selector | service without pods behind it (e.g. ExternalName) | use a service with a selector |
| Agent starting | pod of the Edge agent not ready yet | look at the events of the deployment `con10er-agent` in `con10er-system` (image reachable?) |
| Error at the cluster | rights in `con10er-system` missing | apply con10er-rbac.yaml of 0.4 |

The assistant answers questions like "Why has build-vm no entrance?" with the tool `host_platforms`.
