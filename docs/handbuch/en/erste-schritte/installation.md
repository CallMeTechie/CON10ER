---
title: Install CON10ER on your server
summary: Install CON10ER with Docker Compose on a home server or VPS. CON10ER then manages the Docker of that very server.
order: 20
runtimes: [docker]
related: [erste-schritte/erste-anmeldung, betrieb/installation, betrieb/reverse-proxy, hosts/docker]
keywords: [install, setup, docker compose, home server, nas, vps, docker socket, setup token]
updated: 0.2.0
questions: How do I install CON10ER on my NAS? | Do I need a domain for CON10ER?
---

The easiest way: CON10ER runs as a container on your server and manages the Docker on exactly that server through the **Docker socket**. After the installation this server shows up by itself as the host `local` (“this server”); you don't need to add it. You connect more servers later under **Hosts → Add host**, see [Agent](hb:hosts/agent).

## What you need {#voraussetzungen}

- A Linux server with **Docker Engine 24** or newer and the Compose plugin (`docker compose`). `amd64` and `arm64` processors are supported.
- About 200 MB of free space for CON10ER itself.
- Later, for passkeys and access from outside, a domain name. To start with, the IP address in your home network is enough.

> [!WARNING]
> Whoever can use the Docker socket has root rights on the server. Protect CON10ER like root access: strong passwords, a second factor and never exposed to the internet unprotected.

## Installation in four steps {#schritte}

1. Create a directory and download the Compose file.
2. Write the group ID of the Docker socket and the version to the `.env` file.
3. Start CON10ER with `docker compose up -d`.
4. Get the **setup token** from the log and open `http://<server>:8080` in your browser.

```bash Terminal
mkdir -p /opt/con10er && cd /opt/con10er
curl -fsSLO https://raw.githubusercontent.com/CallMeTechie/CON10ER/main/deploy/docker-compose.yml
echo "DOCKER_GID=$(stat -c %g /var/run/docker.sock)" > .env
docker compose up -d
docker logs con10er 2>&1 | grep setup_token
```

The Compose file starts CON10ER as a normal user with a read-only file system. The container reaches the socket through the socket's group (`DOCKER_GID`), not as root.

> [!TIP]
> For production, pin a version, for example `CON10ER_VERSION=0.2.0` in the `.env`. Then you update on purpose and not by accident.

## Where your data lives {#daten}

Everything CON10ER remembers lives in the volume `con10er_data` under `/data`: the database `con10er.db`, the master key `secret.key` and the internal certificate authority for agents. Back up this volume, see [Back up CON10ER](hb:betrieb/sicherung).

## When something doesn't work {#probleme}

- **No setup token in the log:** an account already exists. Sign in with it.
- **“permission denied” on the Docker socket:** `DOCKER_GID` is wrong. Check it with `stat -c %g /var/run/docker.sock` and restart.
- **Page not reachable:** check with `docker ps` that the container runs and port 8080 is free.
