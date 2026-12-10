---
title: Docker TCP with TLS
summary: Connect a Docker host directly through its Docker API, without an agent. The connection runs over TCP with mutual TLS, usually on port 2376.
order: 40
runtimes: [docker]
related: [hosts/agent, hosts/podman, hosts/docker, hosts/labels]
open_in: /hosts/new?type=tcp
open_in_label: Add host
keywords: [docker tcp, tls, 2376, without agent, dockerd, remote api, tlsverify, ca.pem, cert.pem, key.pem, certificate, client certificate]
updated: 0.2.0
questions: Can I connect a Docker host without an agent? | Why does the TLS handshake fail?
---

Some servers already expose their Docker API over TCP, secured with TLS. CON10ER can talk to such hosts directly. No agent runs on the host then; CON10ER connects to the Docker daemon itself.

This is handy for existing servers where you don't want to start anything extra. For new servers we recommend the [agent](hb:hosts/agent): it needs no open port and can do more.

## When Docker TCP fits {#wann}

- CON10ER can reach the host over the network, for example in the same LAN or VPN.
- Docker already runs with TLS on port 2376 there, or you may set up the daemon that way.
- You don't need host statistics or the host terminal.

> [!WARNING]
> Never expose the Docker API without TLS. Whoever reaches it has root rights on the host. That's why CON10ER only connects with mutual TLS: the daemon checks CON10ER's certificate and CON10ER checks the daemon's.

## Prepare the Docker daemon {#daemon}

The daemon must listen on TCP and only accept clients with a certificate from its CA. On the host you need three files for this: the CA certificate `ca.pem`, the server certificate `server-cert.pem` and the server key `server-key.pem`.

```bash Terminal
dockerd -H unix:///var/run/docker.sock \
  -H tcp://0.0.0.0:2376 --tlsverify \
  --tlscacert=ca.pem \
  --tlscert=server-cert.pem \
  --tlskey=server-key.pem
```

Usually you put these options permanently into `/etc/docker/daemon.json` or into Docker's systemd unit and restart Docker.

> [!NOTE]
> The server certificate must contain the name or IP address CON10ER uses to reach the host (as a Subject Alternative Name). Otherwise CON10ER rejects the connection.

## Certificates for CON10ER {#zertifikate}

CON10ER signs in to the daemon with its own **client certificate**. It must be signed by the same CA the daemon trusts (`--tlscacert`). So you need:

- `ca.pem`: the CA that signed the daemon's certificate.
- `cert.pem`: the client certificate for CON10ER.
- `key.pem`: the matching private key.

These are the same files the `docker` command uses with `--tlsverify` on your computer. CON10ER stores them encrypted with the server key (`CON10ER_SECRET_KEY`). It never shows the private key again.

## Connect the host {#verbinden}

1. Open **Hosts** and click **Add host**. [Open in CON10ER: Add host](app:/hosts/new?type=tcp)
2. Under **1 · Connection type**, pick the card **Docker TCP with TLS**.
3. In **Host**, enter the name or IP address, without `tcp://` and without port, for example `build-vm.example.com`.
4. Leave **Port** at `2376` if your daemon listens there.
5. Paste the contents of `ca.pem`, `cert.pem` and `key.pem` into the three fields.
6. Click **Test connection**. On success CON10ER shows “Connected” with the Docker version, the number of containers and the host name.
7. On the right, under **3 · Name and labels**, enter a name and optionally a location and labels.
8. Click **Add host**. The host shows up in the list right away.

After the test CON10ER also shows the CA fingerprint below the fields and how long the client certificate is valid.

> [!TIP]
> CON10ER tests the connection once more when you add the host. A host that doesn't answer is never saved.

## What works without an agent {#funktionen}

- **Containers, images, networks, volumes, logs** and the container terminal run through the Docker API.
- **Stacks** run with `docker compose`. CON10ER hands Compose a private socket that forwards over TLS.
- **Files and backups** run through short-lived helper containers on the host. The helper images (by default `busybox` and the restic image) must be pullable there.
- **Vulnerability scans** start a scanner container that mounts the host's `/var/run/docker.sock`.
- **Host statistics and the host terminal** are not available. They need the [agent](hb:hosts/agent).

## Renew certificates {#erneuern}

Certificates expire at some point. This is how you replace them:

1. Open **Hosts** and choose **Edit** on the host.
2. Next to **Connection**, click **Change**.
3. Paste the new certificates. If you leave the certificate fields empty, the stored ones stay.
4. Save. CON10ER tests the new connection before saving.

You can also change host and port here if the server moves.

## When the connection fails {#probleme}

The test names the reason in plain words. The most common ones:

- **Connection refused:** Docker doesn't listen on TCP or a firewall blocks the port. Check that `dockerd` runs with `-H tcp://0.0.0.0:2376 --tlsverify`.
- **No TLS service:** Docker answers on the port without TLS, or another service does. `--tlsverify` is missing.
- **Certificate not signed by the CA:** `ca.pem` doesn't match the daemon's certificate.
- **Certificate doesn't match the host:** use exactly the name or IP address from the server certificate.
- **Client certificate rejected:** `cert.pem` comes from another CA than the one the daemon trusts.
- **Certificate expired:** create new certificates and renew them as described above.
- **Timeout:** wrong address, or a firewall drops the packets.

You can also check from the CON10ER server with the Docker client whether the certificates fit:

```bash Terminal
docker --tlsverify \
  --tlscacert=ca.pem --tlscert=cert.pem --tlskey=key.pem \
  -H tcp://build-vm.example.com:2376 version
```
