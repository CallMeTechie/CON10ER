---
title: Gateway per host: tunnel, direct, local
summary: On every host whose services should be public, a small gateway runs. The mode decides how GateControl reaches it. Here you find which mode fits, how you set up the gateway and what the firewall needs.
order: 20
related: [gatecontrol/anbinden, gatecontrol/heimserver, gatecontrol/probleme]
open_in: /domains/gatecontrol/gateway
open_in_label: Set up gateway
keywords: [gateway, con10er-gateway, mode, tunnel, direct, local, mtls, wireguard, port 8443, firewall, ufw, pairing, pairing code, connection test, probe, heartbeat, project network, docker dns, con10er-gc, decision]
updated: 0.3.0
questions: What is the gateway? | Which mode should I take? | Which port do I have to open in the firewall? | What does the connection test check? | Can I change the mode later?
---

## What the gateway is {#was}

The **gateway** is a small container called `con10er-gateway` on the host. It takes requests from GateControl and passes them on to your services in the project network. It finds the services through Docker DNS under their names, for example `web.shop-prod_default`.

To keep this safe, the gateway is built lean:

- no Docker socket, no host network, read-only file system;
- it only joins the networks of the projects that have routes;
- it only reaches addresses in these networks, nothing else on the host.

Without a gateway the services of a host are only reachable internally, even when GateControl is connected. CON10ER sets the version of the gateway and updates it itself.

## The three modes {#modus}

The mode decides how **GateControl reaches the gateway**. The other direction is always the same: the gateway signs in to GateControl over HTTPS, fetches its settings and sends a heartbeat every 30 seconds.

| Mode | For | How GateControl reaches the gateway | Incoming port |
|---|---|---|---|
| **Direct** | VPS or server with a fixed public IP | by mTLS on one port of the host (default 8443) | yes, one |
| **Tunnel** | home server without a public IPv4 (DS-Lite, CGNAT) | through a WireGuard tunnel the gateway builds itself | no |
| **Local** | GateControl runs on the same machine | through the Docker network `con10er-gc` | no |

**Direct:** one port is enough for everything: HTTP, management and all TCP routes. GateControl and the gateway identify each other with certificates (mTLS). Without a certificate nobody gets through.

**Tunnel:** the gateway builds the connection from the inside out. You need no port forwarding on the router. More under [Home servers without a fixed IP](hb:gatecontrol/heimserver).

**Local:** GateControl and the gateway talk in their own Docker network `con10er-gc`. There is no port and no tunnel.

## Which mode fits? {#entscheiden}

CON10ER proposes the mode itself. It compares the public IP of the host with the one of GateControl:

1. If the host has **the same** public IP as GateControl, GateControl runs there. Take **Local**.
2. If the host has **its own fixed public IPv4**, take **Direct**. That is the shortest way.
3. If CON10ER knows **no** public IPv4 of the host (home network, DS-Lite, CGNAT), take **Tunnel**.

Both ways from outside are encrypted and mutually authenticated. Direct opens a port, tunnel does not. If you are not sure whether your connection has a public IPv4, read [Whether you have a public IPv4](hb:gatecontrol/heimserver#ipv4).

## Setting up a gateway {#einrichten}

You need a connection to GateControl (see [Connecting GateControl](hb:gatecontrol/anbinden)). Then:

1. Open **Domains › GateControl** and click **+ Set up gateway**. [Open in CON10ER: Set up gateway](app:/domains/gatecontrol/gateway)
2. **Host:** choose the host. Hosts with Swarm or Kubernetes cannot be chosen yet; they get their own way later.
3. **Mode:** take the proposal or choose another one. With **Direct** you set the port (default 8443). If CON10ER does not know the public IP of the host, you enter it.
4. **Pairing:** CON10ER does the rest itself (see [Pairing](#kopplung)).
5. **Connection test:** GateControl checks both directions (see [Connection test](#test)).
6. **Done:** the gateway runs. Now you can give a stack on this host a domain (see [Giving a project a domain](hb:domains/projekt)).

The AI assistant can guide you through the same steps, also through MCP and the REST API.

## Pairing {#kopplung}

During pairing the gateway and GateControl get to know each other. You do not have to type anything. Using the integration token, CON10ER:

1. creates the gateway in GateControl, with this host and the mode;
2. fetches a **pairing code**. It is valid for 10 minutes and only once;
3. redeems the code and stores the credentials of the gateway (`gateway.env`) encrypted;
4. starts the container and writes the file into its volume, never as an environment variable;
5. with **Direct**, publishes the port. The gateway creates its key itself and has its certificate signed by GateControl. The key never leaves the host;
6. connects the gateway to the project networks.

You see these steps live in the wizard. All of them are in the audit log, too.

## Firewall {#firewall}

Only in **Direct** mode does the host need an open port, default 8443. Best allow it only for the IP addresses of GateControl. CON10ER shows you matching rules for `ufw`, for example:

```bash
ufw allow from 203.0.113.5 to any port 8443 proto tcp
ufw allow from 2001:db8:5::5 to any port 8443 proto tcp
```

Other addresses do not get through anyway, because the gateway asks for a client certificate. The rule keeps scanners away, though. If your hoster has its own firewall (for example Hetzner Cloud), open the port there as well.

With **Tunnel** and **Local** you open nothing. The gateway only has to reach GateControl over HTTPS, with Tunnel also the WireGuard port of GateControl (usually UDP 51820).

## Connection test {#test}

In the connection test GateControl checks whether everything fits together:

- **Gateway → GateControl:** the gateway signs in and sends its heartbeat.
- **GateControl → gateway:** GateControl reaches the gateway through the mode, with the time in milliseconds.
- **Project networks reachable:** the gateway is in the networks of the projects with routes. Without routes there is nothing to check yet.
- **Probe route:** GateControl fetches a test page through the gateway, the same way as for real routes.
- **Port from outside:** only with Direct; GateControl builds a TLS connection to the port.

If a line says **unknown**, your version of GateControl cannot check it yet. You repeat the test later under **Details** with **Test again**.

## After the setup {#danach}

From now on CON10ER creates the routes for services on this host in GateControl and keeps them up to date. The DNS records of your domains point to the IP of **GateControl**, not to the host. GateControl gets the certificates (see [Certificates by GateControl](hb:gatecontrol/zertifikate)).

The table **Gateway per host** shows mode, status, version, last heartbeat and the number of routes for every host. If a gateway fails, it says **offline** there, and you get a notification.

## Changing the mode {#wechseln}

Under **Details** click **Change mode**. CON10ER pairs the gateway again in the new mode and creates the container again. The routes stay. During the change the services of the host are briefly not reachable.

Switching from **Tunnel** to **Direct** only works when no UDP routes point to the gateway.

## Removing a gateway {#entfernen}

Under **Details** click **Remove gateway**. CON10ER deletes the gateway in GateControl with its routes and the container with its volume on the host. The routes stay stored in CON10ER. The services of the host are only reachable internally afterwards, until you set up a gateway again.

## Updates {#updates}

The version of the gateway belongs to CON10ER. After an update of CON10ER it rolls out the matching version on all hosts; the table then briefly says **Updating** with the versions before and after. GateControl itself does not update container gateways.
