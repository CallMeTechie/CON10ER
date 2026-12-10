---
title: More hosts with the agent
summary: Connect more servers through the CON10ER agent. It opens an outbound, encrypted connection – you don't have to open any port on the host.
order: 20
runtimes: [docker]
related: [hosts/docker, hosts/labels, betrieb/update, zugriff/host-terminal]
open_in: /hosts
open_in_label: Hosts
keywords: [agent, add host, remote, enroll, enrollment, token, fingerprint, mtls, con10er-agent]
updated: 0.2.0
questions: How do I connect my second server? | Why does my agent not connect?
---

With the **agent** you manage any number of further Docker servers. The agent is a small container on the server. It signs in to CON10ER and only passes on allowed Docker commands.

![The agent connects to CON10ER on its own. No port is opened on the host.](agent-en.svg)

## Add a host {#hinzufuegen}

1. Open **Hosts** and click **Add host**. [Open in CON10ER: Hosts](app:/hosts)
2. Enter a name and click **Create command**.
3. Copy the command and run it on the new server.
4. Wait a moment: as soon as the agent is connected, CON10ER shows “… is connected”.

For this to work, the new server must reach CON10ER at the address in `CON10ER_PUBLIC_URL`, for example `https://con10er.example.com`.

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

The agent creates its own key and gets a certificate for 90 days, which it renews automatically. The connection is a WebSocket with mutually verified TLS 1.3. Docker commands for Swarm, plugins, secrets and configs are blocked in the agent.

> [!TIP]
> With `CON10ER_AGENT_DENY_PRIVILEGED=true` the agent also rejects privileged containers that could take over the host. Vulnerability scans need the Docker socket, though, and don't run with this option.

## When the agent doesn't connect {#probleme}

- **Token expired:** create a new token and run the command again.
- **Server not reachable:** check `curl https://con10er.example.com/healthz` from the host.
- **Fingerprint doesn't match:** the command comes from another CON10ER installation, or someone sits in between. Don't skip this.
- **Host removed:** the agent's certificate is revoked. To connect again, add the host anew.
