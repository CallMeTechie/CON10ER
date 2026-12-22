---
title: Install CON10ER on your server
summary: Install CON10ER with one line or by hand with Docker Compose on a home server or VPS. CON10ER then manages the Docker of that very server.
order: 20
runtimes: [docker]
related: [erste-schritte/erste-anmeldung, betrieb/installation, betrieb/reverse-proxy, hosts/docker]
keywords: [install, setup, install.sh, installation script, one-liner, curl, docker compose, home server, nas, vps, docker socket, setup token, ssh tunnel, con10er_bind, firewall]
updated: 0.11.0
questions: How do I install CON10ER on my NAS? | Do I need a domain for CON10ER? | What does the installation script do? | Why can't I reach port 8080 after installing with --edge?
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

The script asks for the port (default `8080`), an optional domain, whether ports 80 and 443 should be opened for [CON10ER Edge](hb:domains/edge) and the server's own HTTPS, and whether the web interface should be reachable [on the server itself only](#nur-lokal). Then it shows how to reach the web interface and the **setup token** for your admin. The script talks German.

> [!TIP]
> Look at a script before you run it with root rights: `curl -fsSLO https://con10er.com/install.sh`, then `less install.sh` and `sh install.sh`. The same file is attached to every release on GitHub, its checksum is in the signed `SHA256SUMS`.

What the script does:

- It checks for Linux, root rights (or sudo or the `docker` group), Docker and `docker compose`. It does not install Docker itself but points you to the instructions.
- It downloads `compose.yaml` of the latest version (or the one chosen with `--version`) from GitHub, over HTTPS only, and stops if the checksum does not match the release's `SHA256SUMS`.
- It creates `/opt/con10er`, the data lives in `/opt/con10er/data`. It writes the version, port and address of the web interface (`CON10ER_BIND`), group of the Docker socket and a **master key** generated once (`CON10ER_SECRET_KEY`) to `.env`, mode `600`. It never overwrites an existing `.env` or existing data.
- It starts CON10ER with `docker compose pull` and `docker compose up -d` and waits until the server is healthy.

Without questions, for example for automation, you pass the answers as options:

```bash Terminal
curl -fsSL https://con10er.com/install.sh | sh -s -- --yes --port 8443 --domain con10er.example.com
```

| Option | Meaning |
|---|---|
| `--dir PATH` | Installation directory, default `/opt/con10er` |
| `--port PORT` | Port of the web interface, default `8080` |
| `--bind ADDRESS` | Address on which the server publishes the port of the web interface, e.g. `127.0.0.1`, `192.168.1.10` or `::1`; `all` for all addresses. Default: all addresses, with `--domain` or `--edge` only `127.0.0.1`, see [below](#nur-lokal) |
| `--local` | Short for `--bind 127.0.0.1`: web interface on the server itself only, access through an SSH tunnel |
| `--domain NAME` | Domain under which CON10ER will be reachable over HTTPS |
| `--edge` | Publish ports 80 and 443 for CON10ER Edge and the server's own HTTPS, see [below](#edge); if they are taken, the script warns and leaves them out |
| `--ipv6`, `--no-ipv6` | Add CON10ER to a Docker network of its own with IPv6 or not, so that it sees the real addresses of IPv6 visitors. Default for a new installation if Docker can do it (version 28 or newer), for an existing one only on request, see [IPv6](hb:domains/edge#ipv6) |
| `--version vX.Y.Z` | This version instead of the latest |
| `--update` | Update an existing installation |
| `--yes` | No questions |

If you run the script again, it detects the installation, shows the installed and the new version and updates only after you confirm (or with `--yes`). Data and `.env` stay; it refuses a downgrade. `--bind` and `--local` also work on an existing installation; otherwise an update doesn't change where the web interface is reachable.

> [!WARNING]
> The `.env` contains the master key. Without it, backed-up data is useless: back it up together with the data directory, see [Back up CON10ER](hb:betrieb/sicherung).

## With CON10ER Edge on 80 and 443 {#edge}

If everything should arrive directly on this server, install with `--edge` and your domain:

```bash Terminal
curl -fsSL https://con10er.com/install.sh | sh -s -- --yes --domain con10er.example.com --edge
```

Next to `compose.yaml` the script creates `compose.edge.yaml`. In it [CON10ER Edge](hb:domains/edge) listens on ports 80 and 443 inside the container, and the server publishes its ports 80 and 443 there. The container still runs as a normal user without extra privileges; Docker allows ports below 1024 in the container's network anyway.

Right after the installation CON10ER listens on port 8080 only and speaks unencrypted HTTP there. Ports 80 and 443 are published but only answer once you switch on HTTPS in the web interface. So that your password doesn't cross the Internet in plain text until then, the script publishes port 8080 only on `127.0.0.1` with `--edge` or `--domain`; you reach it through an SSH tunnel, see [Reachable on the server only](#nur-lokal).

Then four steps to HTTPS over your domain:

1. Point the domain at the server with an A or AAAA record and open ports 80 and 443 in the firewall.
2. On your computer open the SSH tunnel the script shows at the end (`ssh -L 8080:127.0.0.1:8080 <user>@<server>`), open `http://localhost:8080` and create your admin with the setup token.
3. Under **Settings › Server › Certificates & access** switch on HTTPS with Let’s Encrypt for your domain. The HTTPS port is already preset to `443`.
4. Under **Domains › Entrance** set the entrance to **CON10ER Edge**, so that Edge also serves your projects' routes.

From then on CON10ER is reachable at `https://con10er.example.com`. The server's HTTPS and Edge share the ports: Edge answers the hostnames of your projects' routes, your domain and the IP address go to CON10ER itself. Other names show a neutral page, see [Unknown names](hb:domains/edge#unbekannte-namen). Requests to port 8080 are then redirected to HTTPS.

> [!NOTE]
> You choose other host ports before the installation with the variables `CON10ER_EDGE_HTTP_PORT` and `CON10ER_EDGE_HTTPS_PORT`; the script writes them to `.env`. Let’s Encrypt always checks over port 80 from outside, though.

## Reachable on the server only {#nur-lokal}

Docker publishes ports past the host's firewall: a rule in `ufw` or `firewalld` does not protect port 8080. Where the port is reachable is therefore set by the variable `CON10ER_BIND` in `.env`:

| `CON10ER_BIND` | Web interface reachable |
|---|---|
| empty | on all addresses of the server (IPv4 and IPv6), default without domain and without Edge, e.g. in a home network |
| `127.0.0.1` | on the server itself only, default with `--domain` or `--edge` |
| `192.168.1.10` | on this address only, e.g. the one in your home network |

With `127.0.0.1` you reach the web interface from your computer through an SSH tunnel:

```bash Terminal
ssh -L 8080:127.0.0.1:8080 <user>@<server>
```

While the tunnel is open, CON10ER is at `http://localhost:8080` in your browser. Once HTTPS is on, use `https://<domain>`.

You switch an existing installation with the script; data and the rest of `.env` stay unchanged:

```bash Terminal
curl -fsSL https://con10er.com/install.sh | sh -s -- --update --local
```

`--bind all` publishes the web interface on all addresses again. If an installation with Edge runs on all addresses, the script warns on every run and names this command.

> [!NOTE]
> If you put the address into the port by hand before (`CON10ER_PORT=127.0.0.1:8080`), the script splits it into `CON10ER_BIND=127.0.0.1` and `CON10ER_PORT=8080` on the next update. The web interface stays on the same address.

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
- **Page not reachable:** check with `docker ps` that the container runs and port 8080 is free. With `--domain` or `--edge` port 8080 is reachable on the server itself only; open the [SSH tunnel](#nur-lokal).
- **Script reports "Port(s) 80 443 sind belegt" (ports in use):** another web server or reverse proxy uses the ports. The script installs without Edge; free the ports and install again or set up Edge later.
- **`https://<domain>` does not answer:** check that the entrance under **Domains › Entrance** is CON10ER Edge, HTTPS under **Settings › Server › Certificates & access** is on with port `443` and the domain points at the server.
