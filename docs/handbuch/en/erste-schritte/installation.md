---
title: Install CON10ER on your server
summary: Install CON10ER with one line or by hand with Docker Compose on a home server or VPS. CON10ER then manages the Docker of that very server.
order: 20
runtimes: [docker]
related: [erste-schritte/erste-anmeldung, betrieb/installation, betrieb/reverse-proxy, hosts/docker]
keywords: [install, setup, install.sh, installation script, one-liner, curl, docker compose, home server, nas, vps, docker socket, setup token]
updated: 0.4.0
questions: How do I install CON10ER on my NAS? | Do I need a domain for CON10ER? | What does the installation script do?
---

The easiest way: CON10ER runs as a container on your server and manages the Docker on exactly that server through the **Docker socket**. After the installation this server shows up by itself as the host `local` (“this server”); you don't need to add it. You connect more servers later under **Hosts → Add host**, see [Agent](hb:hosts/agent).

## What you need {#voraussetzungen}

- A Linux server with **Docker Engine 24** or newer and the Compose plugin (`docker compose`). `amd64` and `arm64` processors are supported.
- About 200 MB of free space for CON10ER itself.
- Later, for passkeys and access from outside, a domain name. To start with, the IP address in your home network is enough.

> [!WARNING]
> Whoever can use the Docker socket has root rights on the server. Protect CON10ER like root access: strong passwords, a second factor and never exposed to the internet unprotected.

## Installation in one line {#skript}

On a Linux server with Docker one line is enough:

```bash Terminal
curl -fsSL https://con10er.com/install.sh | sh
```

The script asks for the port (default `8080`), an optional domain and whether ports 80 and 443 should be opened for [CON10ER Edge](hb:domains/edge) and the server's own HTTPS. Then it shows the address of the web interface and the **setup token** for your admin. The script talks German.

> [!TIP]
> Look at a script before you run it with root rights: `curl -fsSLO https://con10er.com/install.sh`, then `less install.sh` and `sh install.sh`. The same file is attached to every release on GitHub, its checksum is in the signed `SHA256SUMS`.

What the script does:

- It checks for Linux, root rights (or sudo or the `docker` group), Docker and `docker compose`. It does not install Docker itself but points you to the instructions.
- It downloads `compose.yaml` of the latest version (or the one chosen with `--version`) from GitHub, over HTTPS only, and stops if the checksum does not match the release's `SHA256SUMS`.
- It creates `/opt/con10er`, the data lives in `/opt/con10er/data`. It writes the version, port, group of the Docker socket and a **master key** generated once (`CON10ER_SECRET_KEY`) to `.env`, mode `600`. It never overwrites an existing `.env` or existing data.
- It starts CON10ER with `docker compose pull` and `docker compose up -d` and waits until the server is healthy.

Without questions, for example for automation, you pass the answers as options:

```bash Terminal
curl -fsSL https://con10er.com/install.sh | sh -s -- --yes --port 8443 --domain con10er.example.com
```

| Option | Meaning |
|---|---|
| `--dir PATH` | Installation directory, default `/opt/con10er` |
| `--port PORT` | Port of the web interface, default `8080` |
| `--domain NAME` | Domain under which CON10ER will be reachable over HTTPS |
| `--edge` | Publish ports 80 and 443 for CON10ER Edge and the server's own HTTPS, see [below](#edge); if they are taken, the script warns and leaves them out |
| `--version vX.Y.Z` | This version instead of the latest |
| `--update` | Update an existing installation |
| `--yes` | No questions |

If you run the script again, it detects the installation, shows the installed and the new version and updates only after you confirm (or with `--yes`). Data and `.env` stay; it refuses a downgrade.

> [!WARNING]
> The `.env` contains the master key. Without it, backed-up data is useless: back it up together with the data directory, see [Back up CON10ER](hb:betrieb/sicherung).

## With CON10ER Edge on 80 and 443 {#edge}

If everything should arrive directly on this server, install with `--edge` and your domain:

```bash Terminal
curl -fsSL https://con10er.com/install.sh | sh -s -- --yes --domain con10er.example.com --edge
```

Next to `compose.yaml` the script creates `compose.edge.yaml`. In it [CON10ER Edge](hb:domains/edge) listens on ports 80 and 443 inside the container, and the server publishes its ports 80 and 443 there. The container still runs as a normal user without extra privileges; Docker allows ports below 1024 in the container's network anyway.

Then three steps to HTTPS over your domain:

1. Point the domain at the server with an A or AAAA record and open ports 80 and 443 in the firewall.
2. Open the web interface at `http://<server>:8080` and create your admin with the setup token.
3. Under **Domains › Entrance** set the entrance to **CON10ER Edge** and under **Settings › Server & TLS** switch on HTTPS with Let’s Encrypt for your domain. The HTTPS port is already preset to `443`.

From then on CON10ER is reachable at `https://con10er.example.com`. The server's HTTPS and Edge share the ports: Edge answers the hostnames of your projects' routes, all other requests go to CON10ER itself. Requests to port 8080 are then redirected to HTTPS.

> [!NOTE]
> You choose other host ports before the installation with the variables `CON10ER_EDGE_HTTP_PORT` and `CON10ER_EDGE_HTTPS_PORT`; the script writes them to `.env`. Let’s Encrypt always checks over port 80 from outside, though.

## By hand with Docker Compose {#schritte}

Rather without a script? Then in four steps:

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

Everything CON10ER remembers lives under `/data` in the container: with the installation script in the directory `/opt/con10er/data`, with the installation by hand in the volume `con10er_data`. There you find the database `con10er.db`, the master key `secret.key` (with the script in the `.env` instead) and the internal certificate authority for agents. Back up the data and the `.env`, see [Back up CON10ER](hb:betrieb/sicherung).

## When something doesn't work {#probleme}

- **No setup token in the log:** an account already exists. Sign in with it.
- **“permission denied” on the Docker socket:** `DOCKER_GID` is wrong. Check it with `stat -c %g /var/run/docker.sock` and restart.
- **Script reports „Prüfsumme … stimmt nicht“ (checksum does not match):** the downloaded file is not the release's. The script changed nothing; try again later or install by hand.
- **Script reports „compose.yaml … konnte nicht geladen werden“ (could not be downloaded):** older releases don't ship the file. Choose a newer version with `--version` or install by hand.
- **Page not reachable:** check with `docker ps` that the container runs and port 8080 is free.
- **Script reports "Port(s) 80 443 sind belegt" (ports in use):** another web server or reverse proxy uses the ports. The script installs without Edge; free the ports and install again or set up Edge later.
- **`https://<domain>` does not answer:** check that the entrance under **Domains › Entrance** is CON10ER Edge, HTTPS under **Settings › Server & TLS** is on with port `443` and the domain points at the server.
