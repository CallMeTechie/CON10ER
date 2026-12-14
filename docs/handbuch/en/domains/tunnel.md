---
title: No public IPv4: tunnel
summary: Home servers behind DS-Lite or CGNAT cannot be reached from outside. A Cloudflare Tunnel turns the direction around – set up step by step, with live check and troubleshooting.
order: 35
related: [domains/proxy, domains/zertifikate, domains/probleme]
open_in: /domains/proxy/tunnel
open_in_label: Set up tunnel
keywords: [tunnel, cloudflare, cloudflared, cloudflare tunnel, ds-lite, cgnat, carrier-grade nat, ipv4, ipv6, home server, nas, raspberry pi, port forwarding, router, zero trust, public hostname, cfargotunnel, 7844, quic]
updated: 0.3.0
questions: My connection uses DS-Lite – how do I make my domains reachable? | How do I find out whether I have a public IPv4? | Why do I get no Let’s Encrypt certificate behind the tunnel? | The tunnel stays at “Connecting” – what now?
---

## What this is about {#worum}

For visitors to reach a domain such as `cloud.example.de`, their request has to get to your host. With a server in a data centre this is easy: it has a **public IPv4 address**, the DNS record points to it, and the proxy accepts the requests on ports 80 and 443.

At home this often does not work. Many connections no longer have a public IPv4 of their own:

- **DS-Lite** (Dual-Stack Lite, common with cable and fibre): your router gets a real IPv6, but for IPv4 it shares one address with many other customers. Port forwarding for IPv4 in the router does not help, because the requests never reach your router.
- **CGNAT** (carrier-grade NAT, common with mobile, LTE/5G routers and some DSL providers): the provider puts a second NAT in front of your router. Nobody gets through from outside here either.

A **tunnel** turns the direction around: a small program on your host, **cloudflared**, connects from inside to **Cloudflare**. Visitors open your domain at Cloudflare, and Cloudflare sends the request through this existing connection to your host. You need no port forwarding, no public IP and no dynamic DNS.

CON10ER sets this up for you: it starts cloudflared as the container `con10er-tunnel` next to the proxy and forwards everything to the proxy, which routes the requests to your projects as usual. [Open in CON10ER: Set up tunnel](app:/domains/proxy/tunnel)

## Am I affected? {#pruefen}

This is how you find out in two minutes whether your host has a public IPv4:

1. Open your router’s interface (on a FRITZ!Box: **Internet → Online Monitor**) and look for the **IPv4 address** of the internet connection.
2. Run this command on the host. It shows the IPv4 your connection uses on the internet:

   ```
   curl -4 https://ifconfig.co
   ```

3. Compare:
   - **Both addresses are equal:** you have a public IPv4. Forward ports 80 and 443 to the host in your router; you do not need a tunnel.
   - **The router shows no IPv4 or says “DS-Lite”:** no public IPv4 – use the tunnel.
   - **The router’s address starts with `100.64.` to `100.127.`:** CGNAT – use the tunnel.
   - **The router’s address is private** (`10.…`, `172.16.…` to `172.31.…`, `192.168.…`) **or differs from the output:** a second router or the provider sits in front. If you cannot configure the device in front, use the tunnel.

Some providers give you an IPv4 of your own on request (sometimes for a fee) or switch DS-Lite to “dual stack”. That is the alternative to the tunnel.

## What you need {#voraussetzungen}

- A **free Cloudflare account**.
- Your **domain at Cloudflare**: the domain’s name servers point to Cloudflare (you set this at your registrar; Cloudflare guides you when you add the domain).
- The **proxy** on the host. When you set up a tunnel, CON10ER starts the proxy if needed.
- Outbound, the host must reach Cloudflare: **port 7844** (UDP for QUIC, otherwise TCP) and HTTPS (443). This is normally open on home connections.

## Two ways to set it up {#wege}

| | Tunnel token from the dashboard | Automatically with an API token |
|---|---|---|
| What you do at Cloudflare | Create the tunnel, add public hostnames | Create an API token with three permissions |
| What CON10ER does | Start and monitor cloudflared | Also create and update tunnel, hostnames and DNS records |
| New domain on the host | Add the hostname in the dashboard | Happens by itself |
| Permissions CON10ER gets | Only this one tunnel | Tunnels and DNS of the zones you allow |

CON10ER stores both tokens **encrypted** and never shows them again, not even to the assistant. For a start, the tunnel token is recommended.

## Step by step: with a tunnel token {#token}

1. In CON10ER open **Domains → Proxy** and click **Set up tunnel** in the **Tunnel** card. Choose the host and the way **Tunnel token from the Cloudflare dashboard**.
2. Open the [Cloudflare dashboard (Zero Trust)](https://one.dash.cloudflare.com/), then **Networks → Tunnels**, and click **Create a tunnel**.
3. Choose **Cloudflared** and enter a name, for example `con10er-nas-keller`. CON10ER suggests one you can copy.
4. At **Install and run a connector** Cloudflare shows a command such as `cloudflared service install eyJhIjoi…`. Copy it. **You do not need to run it** – CON10ER starts cloudflared.
5. Under **Public Hostnames**, add an entry for every domain of the host:
   - **Subdomain** and **Domain**: for example `cloud` and `example.de`
   - **Service Type**: `HTTP`
   - **URL**: `con10er-proxy:8880`

   Cloudflare adds the DNS record (CNAME) itself. The setup dialog lists the hostnames for you to copy.
6. Back in CON10ER: paste the copied command (or just the token) and click **Save and connect**.
7. In the last step you see live how cloudflared starts, connects to Cloudflare (**four connections** to two data centres near you, such as `fra06` and `ams02`, are normal) and which hostnames pass the tunnel.

**Tip for many subdomains:** a single public hostname `*.example.de` with the same URL covers all subdomains; the proxy routes by hostname. Cloudflare does not add the DNS record for it: add a CNAME `*` to `<tunnel ID>.cfargotunnel.com` (shown in the status as **CNAME target**). Cloudflare’s free certificate covers only one level (`app.example.de`, not `a.app.example.de`).

## Step by step: automatically with an API token {#api}

1. In the dialog choose **Automatically with a Cloudflare API token**.
2. At Cloudflare open [My Profile → API Tokens](https://dash.cloudflare.com/profile/api-tokens), click **Create Token** and **Get started** at **Custom token**.
3. Give it exactly these permissions:
   - `Account · Cloudflare Tunnel · Edit`
   - `Zone · DNS · Edit`
   - `Zone · Zone · Read`

   Under **Zone Resources** choose **Include → Specific zone** and your domain(s).
4. Create the token and copy it (Cloudflare shows it only once).
5. Enter it in CON10ER. You need the **account ID** only if the token sees several accounts. The **name of the tunnel** is up to you (default `con10er-<host>`).
6. CON10ER creates the tunnel, adds a public hostname to the proxy and a proxied CNAME (orange cloud) for every HTTP domain of the host, and starts cloudflared. When you add domains later, CON10ER updates tunnel and DNS; removed domains lose their record again.

CON10ER changes **only DNS records it created itself**. If a record already exists for a name (such as an old A record pointing to your former IP), it stays; the status then shows a problem. Delete the old record at Cloudflare, and CON10ER adds the CNAME at the next sync.

When you **remove** the tunnel you can choose whether CON10ER also cleans up at Cloudflare: delete its DNS records and the tunnel.

## Certificates behind the tunnel {#zertifikate}

With the tunnel, **TLS ends at Cloudflare**: visitors see Cloudflare’s certificate, which Cloudflare issues and renews itself. The way from Cloudflare to your host is encrypted by the tunnel. The host needs **no certificate of its own** for this, and no origin certificate.

For Let’s Encrypt this means:

- **HTTP-01 does not work behind the tunnel.** Let’s Encrypt would have to reach your host on port 80, but the request ends up at Cloudflare. So CON10ER requests **no** HTTP-01 certificates for domains on hosts with a tunnel instead of collecting errors over and over. The domain list shows **TLS at Cloudflare** for these domains.
- **DNS-01 still works.** If you set up a DNS provider for the zone under **DNS & certificates** (at Cloudflare a token with `Zone · DNS · Edit` is enough), the proxy gets real certificates. This is only useful if you access the host directly via HTTPS in your **LAN**, for example through a local DNS record.
- For the way through the tunnel the proxy uses an entry point of its own (`tunnel`, port 8880) that is reachable only in the network `con10er-tunnel` and never published on the host. There is no redirect to HTTPS there – Cloudflare already did that. HSTS, security headers, basic auth and the upload limit apply as usual; **IP allow lists** check the visitor’s address that Cloudflare passes on.

## What does not pass the tunnel {#grenzen}

- **TCP routes** (such as SSH on port 2222 or a database) do not pass the tunnel. Through a tunnel, Cloudflare only forwards HTTP(S) to visitors without their own software. For admin access use a VPN (e.g. WireGuard over IPv6) or Cloudflare Access with cloudflared on your computer.
- **Large uploads:** on the free plan Cloudflare limits requests to 100 MB. For Nextcloud and similar apps, enable smaller parts (“chunked upload”) in the application.
- The traffic goes through Cloudflare. Cloudflare sees the content because TLS ends there. For very confidential services a VPN is the better choice.

## Reading the status {#status}

The **Tunnel** card on **Domains → Proxy** shows for every host with a tunnel:

| Shown | Meaning |
|---|---|
| **Connected** | cloudflared has at least one connection to Cloudflare |
| **Connecting** | cloudflared runs but has no connection yet (see troubleshooting) |
| **Starting** | CON10ER pulls the image or creates the container |
| **Error** | cloudflared does not start or Cloudflare refuses; the message is shown below |
| **Off** | tunnel switched off; the tokens stay stored |

For the hostnames, **Through the tunnel** means that Cloudflare sends the domain to the proxy. **Missing in the tunnel** means: the public hostname is missing in the dashboard. **Points elsewhere**: the hostname in the dashboard has another URL than `con10er-proxy:8880`. **Not known yet**: cloudflared has not received a configuration from Cloudflare yet.

The switch in the card turns a tunnel off and on again. Off means the host’s domains are no longer reachable from outside.

## Troubleshooting {#fehlersuche}

**“Provided Tunnel token is not valid”** – the token is incomplete. Copy the command from the dashboard again completely (the token is very long) and enter it again.

**Stays at “Connecting”, message with `edge discovery` or `DNS query failed`** – the host cannot resolve Cloudflare’s addresses. Check the DNS server of the host or of Docker (`/etc/resolv.conf`), for example with `nslookup region1.v2.argotunnel.com`.

**Stays at “Connecting”, message with `timeout` or `failed to dial`** – outbound port 7844 is blocked. Allow it in the firewall (UDP and TCP). cloudflared tries TCP by itself when QUIC fails.

**“Unauthorized” or “Invalid tunnel secret”** – the token belongs to a tunnel that was deleted or whose token was renewed. Get the current token in the dashboard and enter it again.

**Hostname “Missing in the tunnel”** – in the dashboard, add an entry with URL `con10er-proxy:8880` under the tunnel’s **Public Hostnames**. The view updates within a few seconds.

**The site shows error 502 or 1033 from Cloudflare** – 1033 means no cloudflared is connected; check the card. 502 means Cloudflare does not reach the proxy. Is the URL really `con10er-proxy:8880` (not 80 or 443)? Is the proxy running?

**The site shows 404 from the proxy** – there is no route for the hostname on this host. Add it under **Domains**.

**Endless redirects (ERR_TOO_MANY_REDIRECTS)** – the public hostname points to `https://con10er-proxy:443` or `http://con10er-proxy:80`, where the proxy redirects to HTTPS. Set the URL to `HTTP` and `con10er-proxy:8880`.

**API way: “The API token lacks a permission”** – add the permissions from the section above and do not forget the zone under **Zone Resources**.

**API way: “The zone is not in this Cloudflare account”** – the domain is not at Cloudflare (or in another account). Add it there, or set the CNAME to the **CNAME target** at your DNS provider yourself.

## With the assistant {#assistent}

The assistant can set up the tunnel for you, in the chat as well as through MCP and the REST API. It reads the status (`tunnel_status`), and plans the setup (`tunnel_configure`) and switching on and off (`tunnel_set_enabled`) as plans with approval. **You enter the token yourself**: the plan contains a step for you, and the assistant never sees the value.
