---
title: Apps with special requirements
summary: UDP ports, port 53, firewall, USB devices and host network – what Pi-hole, AdGuard Home, WireGuard, Zigbee2MQTT, Home Assistant and others need from the host and how to set it up safely.
order: 25
runtimes: [docker]
related: [app-vorlagen/installieren, domains/edge, dns/dns-server, betrieb/haertung]
open_in: /apps
open_in_label: Apps
keywords: [udp, port 53, dns, pi-hole, adguard, wireguard, wg-easy, zigbee2mqtt, displix, turn, usb, home assistant, host network, mdns, firewall, ufw, nftables, systemd-resolved, port in use]
updated: 0.11.0
questions: Can CON10ER publish UDP ports? | Why doesn't Pi-hole start because port 53 is in use? | How do I pass a USB stick to a container?
---

Most apps of the catalog are web applications: you reach them through a domain and CON10ER Edge takes care of HTTPS. Some apps need more from the host – a UDP port, port 53, a USB device or the host's network. The install page of these apps shows a hint with a link to this page.

## Edge or direct host port {#edge}

[CON10ER Edge](hb:domains/edge) forwards **HTTP, HTTPS and TCP** to the services. **Edge does not forward UDP.** Anything that speaks UDP (DNS, WireGuard, media streaming via DLNA) is only reachable through a **direct host port**: the port is published with `ports:` in compose.yaml and the host accepts the packets itself.

The templates turn such ports into form fields. Each host port field says which protocol it opens (`TCP`, `UDP` or `TCP+UDP`) and which port in the container it points to. An empty field publishes nothing.

| Way | Protocols | Who accepts | When |
|---|---|---|---|
| Domain through Edge | HTTP/HTTPS, TCP routes | CON10ER server | web interfaces, Git over SSH, MQTT |
| Direct host port | TCP and UDP | the host of the stack | DNS, WireGuard, anything with UDP |

## UDP ports {#udp}

You publish a UDP port by entering a port number in the host port field of the app – e.g. `51820` for WireGuard. CON10ER writes `"51820:51820/udp"` into the stack file. For packets to arrive, the port must also be open in the host's [firewall](#firewall) and, where applicable, at the router or provider.

## Port 53 (DNS) {#port-53}

Pi-hole and AdGuard Home answer DNS queries on **port 53, UDP and TCP**. On Debian and Ubuntu `systemd-resolved` already uses this port for a local stub (`127.0.0.53:53`). Docker then cannot publish port 53 on all addresses and the stack fails with “address already in use”.

This is how you switch the stub off (on the host of the stack, as root):

```bash Debian/Ubuntu
mkdir -p /etc/systemd/resolved.conf.d
printf '[Resolve]\nDNSStubListener=no\n' > /etc/systemd/resolved.conf.d/no-stub.conf
ln -sf /run/systemd/resolve/resolv.conf /etc/resolv.conf
systemctl restart systemd-resolved
ss -tulpn | grep ':53 '   # must show nothing now
```

The host keeps resolving names through the DNS servers `systemd-resolved` knows; only the local stub is gone. Enter the DNS port in the form only afterwards (field “Host port DNS”, empty by default).

## CON10ER's own DNS server {#con10er-dns}

If you manage [DNS zones in CON10ER](hb:dns/dns-server), the CON10ER server itself listens on port 53 (`CON10ER_DNS_LISTEN`, default `:53`) as soon as there is a zone it is responsible for. If Pi-hole or AdGuard Home run on the **same machine** as the CON10ER server, the two get in each other's way. You have three options:

- **Another host:** install Pi-hole or AdGuard Home on another host (e.g. the machine in your home network). This is the easiest way.
- **Switch CON10ER's DNS server off:** if you don't use zones in CON10ER, set `CON10ER_DNS=off` and restart the server.
- **Move CON10ER's DNS server:** set `CON10ER_DNS_LISTEN=:5353` (or a fixed address such as `203.0.113.10:53`) and forward port 53 of the public address there, as described under [In Docker](hb:dns/dns-server#docker). The Pi-hole template publishes port 53 on all addresses – the two services therefore need different ports or addresses.

## Firewall {#firewall}

A published port must be open on the host and – for servers in a data centre – in the provider's firewall. Open it only for the networks that need it.

```bash ufw (home network 192.168.1.0/24)
ufw allow from 192.168.1.0/24 to any port 53 proto udp
ufw allow from 192.168.1.0/24 to any port 53 proto tcp
ufw allow 51820/udp
```

```bash nftables
nft add rule inet filter input ip saddr 192.168.1.0/24 udp dport 53 accept
nft add rule inet filter input ip saddr 192.168.1.0/24 tcp dport 53 accept
nft add rule inet filter input udp dport 51820 accept
```

**Important with Docker:** ports published by Docker bypass the input rules of `ufw`, because Docker writes its own rules into the `DOCKER-USER`/`FORWARD` chains. A “deny” in `ufw` therefore does **not** protect a published container port. On a server with a public IP, restrict such ports in the `DOCKER-USER` chain or in the provider's firewall (cloud firewall, security group) – or don't publish them there at all.

## No open resolver {#offener-resolver}

A DNS resolver that answers queries from the whole internet is abused for **amplification attacks** within hours: attackers send small queries with a forged sender address and your server sends large answers to the victim. Therefore run Pi-hole and AdGuard Home **only in your home network or in a VPN**:

- Don't open port 53 on a public IP, only for the LAN ([firewall](#firewall)).
- On the road you query your resolver through a VPN, e.g. [WireGuard](#wireguard): enter Pi-hole's internal address as DNS in wg-easy.
- The web interface runs through a domain with a login; the DNS port needs no domain.

## WireGuard (wg-easy) {#wireguard}

WireGuard speaks **UDP**, default port **51820**. The template publishes this port (field “Host port WireGuard”) and needs:

- The **capabilities** `NET_ADMIN` and `SYS_MODULE` – the container sets up the interface `wg0` and forwarding.
- The **sysctls** `net.ipv4.ip_forward=1` and `net.ipv4.conf.all.src_valid_mark=1` (the template sets them for the container).
- A **kernel with WireGuard** (every current Linux kernel from 5.6).
- The port **51820/udp open** in the host firewall, the router (port forwarding) or the cloud firewall.
- A **public address** (field “Public host”) under which the devices reach the server – an IP or a DNS name pointing to the host.

The web interface of wg-easy runs through a domain with HTTPS; the VPN traffic goes directly through the UDP port, not through Edge.

## USB devices (Zigbee2MQTT and others) {#usb}

Zigbee2MQTT talks to a **Zigbee adapter** – usually a USB stick, sometimes a network adapter. Docker passes a USB device to the container with `devices:`; the template turns this into the field “USB device on the host”.

- **Which host:** the stick is plugged into the host the stack runs on. Choose exactly this host when installing.
- **Which path:** use the stable path under `/dev/serial/by-id/`, not `/dev/ttyUSB0` – the numbers change on reboot. On the host `ls -l /dev/serial/by-id/` shows the devices.
- **Permissions:** the device usually belongs to the group `dialout`. The Zigbee2MQTT container runs as root by default and may access it; if it runs as another user it needs the group (`group_add: [dialout]`).
- **Network adapters:** leave the field empty and enter the address in Zigbee2MQTT's setup wizard (e.g. `tcp://192.168.1.20:6638`).

If the path changes (another stick, another port), adjust it in the values of the stack and deploy again.

## DispliX {#displix}

DispliX is a commercial product. Its image `callmetechie.de/displix-server` is **private**: it can only be pulled with a valid licence key.

**Before you install**, create a **registry login** in the [vault](hb:schwachstellen/registries#hinzufuegen):

| Field | Value |
|---|---|
| Registry | `callmetechie.de` |
| User name | `lizenz` |
| Password | your licence key (`DPLX-…`) |
| Registry use | **For image pulls**, for scans also **For vulnerability scans** |

Check it with **… › Test login**. It applies to all hosts of the tenant; you do not have to log in on the host itself. Without this login or with an expired licence the deploy stops while pulling the image. Create it then and deploy the stack again.

**After installing**, DispliX first asks for the licence key; nobody can sign in before that. Right after it, sign in with `admin@displix.local` and the password `displix`. This password is publicly known; DispliX immediately asks for your own e-mail address and a new password.

**DispliX Share** (screen sharing) is off. When you switch it on, a relay (TURN) starts that does not run through Edge:

- Enter the **public IPv4 of the host**. Without it CON10ER refuses the stack, so that the ports are not open on every address.
- Open **UDP 3478**, **TCP 3478** and **UDP 49160–49200** in the host firewall and at the provider. These ports are fixed, so only one DispliX with Share fits on each public address.
- If the share page should have a name of its own (e.g. `share.example.com`), enter it and add it as an extra name of the domain after installing.

## Home Assistant and the host network {#home-assistant}

The template starts Home Assistant in the regular project network. That is enough for everything Home Assistant reaches by IP or cloud. Devices that announce themselves by **multicast** (mDNS/Zeroconf, SSDP/UPnP, e.g. Chromecast, Sonos, HomeKit) or need **Bluetooth** are only found in the **host's network**.

If you want that, change the stack file after the installation: add `network_mode: host` to the service `homeassistant` and remove the `ports:` block. Home Assistant is then reachable directly at `http://<host>:8123`. A domain through Edge needs the project network; with the host network you use the direct port or a reverse proxy of your own. Behind a domain, `configuration.yaml` also needs `http: use_x_forwarded_for: true` and `trusted_proxies`.

## Port in use? {#port-belegt}

### The port check {#portpruefung}

CON10ER checks host ports before anything starts: on the install page of an app live while you type the port number, once more on the server when you click **Install**, and in the stack under **Check & deploy**. It checks per host and per protocol – a field with `TCP+UDP` means two checks. In a stack every entry under `ports:` counts, including `/udp`, ranges such as `9000-9002:9000-9002` and fixed addresses such as `127.0.0.1:8080:80`.

How CON10ER goes about it:

1. **Containers of the host:** if a running container holds the port (same protocol, the same or an overlapping address – `0.0.0.0` overlaps every address), it is in use. If you may see the containers of the host, the check names the container and links it or its stack; otherwise it only says “in use by another container”. Containers of the stack itself do not count – a deploy replaces them.
2. **CON10ER itself:** on the server's machine CON10ER knows its own ports: the web interface (`CON10ER_LISTEN`, its own HTTPS), [Edge](#edge) with 80/443 and the TCP routes, and the [DNS server](#con10er-dns) on 53 once it listens.
3. **Programs outside Docker:** for ports no container holds, CON10ER briefly starts a probe container (the helper image of the file browser, command `true`) that publishes exactly these ports. Docker binds them just like the real deploy; if it reports “address already in use”, a program on the host holds the port – such as `systemd-resolved`, a web server or `dnsmasq`. The container is removed right away. This goes through the Docker API of the host and therefore works the same on this server, on agent hosts and on TCP hosts.

The states:

| State | Meaning | Install |
|---|---|---|
| **free** | Nothing holds the port; Docker can bind it. | possible |
| **in use** | A container, CON10ER or a program definitely holds it – the deploy would fail. The check proposes the next free port (**Suggest the next free port**). | blocked until you choose another port or free it |
| **unknown** | CON10ER could not check: host offline, probe container switched off (`CON10ER_PORT_PROBE=off`), Swarm or Kubernetes. Containers of the host are taken into account anyway. | possible |
| **held by this stack** | A container of the same stack holds it (stacks only). | possible |

Hints such as [port 53](#port-53), ports below 1024, [UDP](#udp) with the [firewall](#firewall) or the ports of [Edge](#edge) never block – they only explain what you still have to set up on the host. In a stack the check does not block the deploy, but **Check & deploy** shows a port in use.

### Look for yourself {#selbst-nachsehen}

If a deploy still fails with “address already in use” or “port is already allocated” (for example because the host changed since the check), something else already uses the port:

1. Who uses it? On the host: `ss -tulpn | grep ':53 '` (adjust the port) and `docker ps --format '{{.Names}}\t{{.Ports}}'`.
2. **Port 53:** usually `systemd-resolved` ([switch the stub off](#port-53)), `dnsmasq` or [CON10ER's own DNS server](#con10er-dns).
3. **Ports 80/443:** they belong to CON10ER Edge or the reverse proxy. Web apps need no host port – use a domain.
4. Another stack uses the same port: choose another port number in the form (e.g. `5380` instead of `53` for a second web interface) or remove the port there.
5. Then **Deploy** in the stack – the draft is kept.
