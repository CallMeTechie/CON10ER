---
title: Podman
summary: Manage Podman hosts just like Docker hosts – through the agent, through the Podman socket on this server or over TCP with TLS. Supported from Podman 4.1.
order: 30
runtimes: [podman]
related: [hosts/agent, hosts/docker-tcp, hosts/docker, stacks/was-ist-ein-stack]
open_in: /hosts/new?type=podman
open_in_label: Add host
keywords: [podman, rootless, rootful, podman socket, podman.sock, libpod, quadlet, podman-restart, selinux, xdg_runtime_dir]
updated: 0.4.0
questions: Does CON10ER work with Podman? | How do I connect rootless Podman?
---

Podman is an alternative to Docker. It runs without a central daemon and often without root. Through its socket Podman offers a Docker-compatible API. That's why CON10ER manages Podman hosts almost exactly like Docker hosts: containers, stacks, images, volumes, files, backups and scans.

CON10ER recognises Podman by its version information and shows the badge **Podman** on the host. **Podman 4.1** or newer is supported. With older versions the connection test warns you, because `docker compose` doesn't work reliably with them.

## Turn on the Podman socket {#socket-einschalten}

Whichever connection you choose: the Podman socket must be running. On the Podman host you turn it on like this:

```bash Terminal
# rootful: /run/podman/podman.sock
sudo systemctl enable --now podman.socket

# rootless: $XDG_RUNTIME_DIR/podman/podman.sock
systemctl --user enable --now podman.socket
```

Rootless means: the containers run with the rights of your user instead of root. That is safer but has a few limits, see [Differences to Docker](#unterschiede).

## Which connection fits? {#verbindung}

Under **Add host**, pick the card **Podman**. Below it you decide how CON10ER reaches Podman:

| Connection | When | What's missing |
|---|---|---|
| **Through the agent** (recommended) | Podman on another server, also behind NAT or a firewall | nothing |
| **Socket on this server** | Podman runs on the same machine as CON10ER | host terminal |
| **TCP with TLS** | Existing hosts that shouldn't run an agent | host statistics, host terminal |

## Through the agent {#agent}

1. Open **Hosts** and click **Add host**. [Open in CON10ER: Add host](app:/hosts/new?type=podman)
2. Pick the card **Podman** and below it **Through the agent**.
3. On the right, under **3 · Name and labels**, enter a name and optionally a location and labels.
4. Click **Add host**. CON10ER shows a `podman run` command.
5. Run the command on the Podman host. It is valid for 15 minutes.
6. As soon as the agent is connected, CON10ER shows “… is connected”.

The command mounts the Podman socket into the agent as `/var/run/docker.sock`:

```bash Terminal
podman run -d --name con10er-agent --restart unless-stopped --network podman \
  -v /run/podman/podman.sock:/var/run/docker.sock \
  -v con10er-agent:/var/lib/con10er-agent \
  --read-only --security-opt no-new-privileges:true \
  --security-opt label=disable \
  -e CON10ER_SERVER_URL=https://con10er.example.com \
  -e CON10ER_ENROLL_TOKEN=<token> \
  -e CON10ER_CA_FINGERPRINT=<fingerprint> \
  ghcr.io/callmetechie/con10er-agent:0.2.0
```

`--network podman` puts the agent into the bridge network of Podman; only from there CON10ER Edge reaches the project networks, rootless Podman in particular. `--security-opt label=disable` is needed because SELinux would otherwise keep the agent away from the socket. With rootless Podman, replace `/run/podman/podman.sock` with `$XDG_RUNTIME_DIR/podman/podman.sock` and run the command as your user.

> [!TIP]
> Podman doesn't start containers by itself after the host reboots, not even with `--restart unless-stopped`. Turn on `podman-restart.service` for that (`sudo systemctl enable podman-restart.service`, rootless with `systemctl --user`) or create a Quadlet unit for the agent.

If the agent runs without a container directly under systemd, it looks for the socket itself: first `/var/run/docker.sock`, then `/run/podman/podman.sock`, then `$XDG_RUNTIME_DIR/podman/podman.sock`. Set it explicitly with `CON10ER_DOCKER_HOST`. More about the agent in [More hosts with the agent](hb:hosts/agent).

## Socket on this server {#socket}

If Podman runs on the same machine as CON10ER, you don't need an agent. CON10ER then talks to the Podman socket directly.

1. Open **Add host** and pick the card **Podman**, below it **Socket on this server**.
2. Enter the path in **Socket path**. The buttons **rootful** and **rootless** fill in the usual paths `/run/podman/podman.sock` and `/run/user/1000/podman/podman.sock`.
3. Click **Test connection**. CON10ER shows the Podman version and the number of containers.
4. Enter a name on the right and click **Add host**.

If CON10ER runs as a container, the socket must be at the same path inside the container. Add a volume to CON10ER's Compose file for that and restart CON10ER:

```yaml docker-compose.yml
services:
  con10er:
    volumes:
      - /run/podman/podman.sock:/run/podman/podman.sock
```

> [!WARNING]
> The CON10ER process needs read and write access to the socket. Whoever can use the socket controls all containers of this Podman. With rootful Podman that equals root rights on the server.

The path must be absolute, for example `/run/podman/podman.sock`. You change it later under **Edit → Connection → Change**.

## TCP with TLS {#tcp}

Not every Podman version offers its API with TLS itself. Then put a TLS terminator with client certificates in front of the socket, for example `socat`:

```bash Terminal
socat \
  OPENSSL-LISTEN:2376,reuseaddr,fork,verify=1,cert=server-cert.pem,key=server-key.pem,cafile=ca.pem \
  UNIX-CONNECT:/run/podman/podman.sock
```

In CON10ER you then pick **Podman** and below it **TCP with TLS**. The fields are the same as for Docker: host, port (default 2376), `ca.pem`, `cert.pem` and `key.pem`. How to create the certificates and find errors is described in [Docker TCP with TLS](hb:hosts/docker-tcp).

## Differences to Docker {#unterschiede}

- **Stacks:** `docker compose` talks to the Podman socket. Compose v2 needs Podman 4.1 or newer. With Podman 4.9, `docker compose ps` doesn't show published ports. The ports work anyway.
- **Image names:** Podman resolves short names like `busybox:1.37` to `docker.io/library/busybox:1.37`.
- **Scans:** the scanner mounts the Podman socket. With “Socket on this server” that is the path you entered, otherwise `/run/podman/podman.sock`. Rootless Podman behind the agent or TCP additionally needs the rootful socket for this.
- **Rootless:** ports below 1024 and bind mounts outside your home directory only work with permission. For ports set for example `net.ipv4.ip_unprivileged_port_start=80`, for bind mounts you need rights on the path.
- **Host terminal:** only through the agent. Host statistics are available through the agent and with the socket on this server.

> [!NOTE]
> The AI assistant and the MCP server work on Podman hosts just like on Docker hosts.

## Domains and CON10ER Edge {#domains}

From 0.4 on Podman is officially supported and tested, rootful and rootless (Podman 4.9). With rootful Podman as a socket on this server CON10ER Edge forwards directly. With rootless Podman the container addresses live in the network namespace of your user: Edge then needs the agent as a container of this user (with `--network podman`). The hosts list shows "rootless" or "rootful" at the host. More in [Platforms and entrance](hb:hosts/plattformen#docker-podman).
