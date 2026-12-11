---
title: More hosts with the agent
summary: Connect more servers through the CON10ER agent, with Docker or Podman. It opens an outbound, encrypted connection – you don't have to open any port on the host.
order: 20
runtimes: [docker, podman]
related: [hosts/docker, hosts/podman, hosts/docker-tcp, hosts/swarm, hosts/kubernetes, hosts/labels, betrieb/update, zugriff/host-terminal]
open_in: /hosts/new
open_in_label: Add host
keywords: [agent, add host, remote, enroll, enrollment, token, fingerprint, mtls, con10er-agent, connection type, connect later]
updated: 0.2.0
questions: How do I connect my second server? | Why does my agent not connect?
---

With the **agent** you manage any number of further servers with Docker or Podman. The agent is a small container on the server. It signs in to CON10ER and only passes on allowed Docker commands.

For a Docker Swarm the agent runs on a manager node, see [Swarm](hb:hosts/swarm). Kubernetes clusters need no agent: CON10ER talks directly to the API server, see [Kubernetes](hb:hosts/kubernetes).

You don't need to connect the server CON10ER itself runs on: it is already there as the environment `local`, see [This server](hb:hosts/docker).

![The agent connects to CON10ER on its own. No port is opened on the host.](agent-en.svg)

## Add a host {#hinzufuegen}

1. Open **Hosts** and click **Add host**. [Open in CON10ER: Add host](app:/hosts/new)
2. Under **1 · Connection type**, pick the card **Agent**. It is marked “Recommended” and already selected.
3. Under **Runtime on the host**, choose whether **Docker** or **Podman** runs there.
4. On the right, under **3 · Name and labels**, enter a name and optionally a location and labels.
5. Click **Add host**. CON10ER now shows the command for the agent.
6. Copy the command and run it on the new server.
7. Wait a moment: as soon as the agent is connected, CON10ER shows “… is connected”.

For this to work, the new server must reach CON10ER at the address in `CON10ER_PUBLIC_URL`, for example `https://con10er.example.com`.

If you can't access the server right now, click **Connect later**. The host then shows up in the list with the status **Pending**. With **Enroll** on its card you get a new command later.

> [!TIP]
> For Podman hosts CON10ER creates a `podman run` command. What to change for rootless Podman is described in [Podman](hb:hosts/podman#agent).

## The name {#name}

The name shows up everywhere: in lists, with stacks, backups and in the audit log. Pick something meaningful like `web-01` or `nas-basement`. 1 to 64 characters are allowed. You can rename the host at any time.

## The command {#befehl}

The command starts the agent with three values:

- **Server address** (`CON10ER_SERVER_URL`): where the agent connects to.
- **One-time token** (`CON10ER_ENROLL_TOKEN`): valid for 15 minutes and only once.
- **CA fingerprint** (`CON10ER_CA_FINGERPRINT`): the agent checks with it that it really talks to your CON10ER.

```bash Terminal
docker run -d --name con10er-agent --restart unless-stopped \
  -v /var/run/docker.sock:/var/run/docker.sock \
  -v con10er-agent:/var/lib/con10er-agent \
  --read-only --security-opt no-new-privileges:true \
  -e CON10ER_SERVER_URL=https://con10er.example.com \
  -e CON10ER_ENROLL_TOKEN=<token> \
  -e CON10ER_CA_FINGERPRINT=<fingerprint> \
  ghcr.io/callmetechie/con10er-agent:0.2.0
```

Instead of `docker run` you can also copy the **Compose variant**. If the token has expired, create a new one with **New token**.

## How the connection is protected {#sicherheit}

The agent creates its own key and gets a certificate for 90 days, which it renews automatically. The connection is a WebSocket with mutually verified TLS 1.3. The agent only lets through the Docker calls CON10ER needs. Plugins, `docker swarm init`, `join` and `leave` and removing nodes are blocked. Swarm services, configs and secrets are only reachable when the agent runs on a manager node; with `CON10ER_AGENT_DENY_PRIVILEGED`, services cannot be created or changed at all.

> [!TIP]
> With `CON10ER_AGENT_DENY_PRIVILEGED=true` the agent also rejects privileged containers that could take over the host. Vulnerability scans need the Docker socket, though, and don't run with this option.

## When the agent doesn't connect {#probleme}

- **Token expired:** create a new token and run the command again.
- **Server not reachable:** check `curl https://con10er.example.com/healthz` from the host.
- **Fingerprint doesn't match:** the command comes from another CON10ER installation, or someone sits in between. Don't skip this.
- **Host removed:** the agent's certificate is revoked. To connect again, add the host anew.
