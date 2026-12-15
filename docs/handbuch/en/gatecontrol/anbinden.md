---
title: Connecting GateControl
summary: GateControl is the public entrance of your services, and it is optional. You need a suitable edition and an integration token; then CON10ER creates the routes in GateControl itself and keeps them up to date.
order: 10
related: [gatecontrol/gateway, gatecontrol/zertifikate, gatecontrol/probleme, domains/routen]
open_in: /domains/gatecontrol
open_in_label: GateControl
keywords: [gatecontrol, connect, integration token, token, api token, con10er integration, scope integration, license, edition, pro, installation, disconnect, clean up, reverse proxy, public, access log, defaults, hsts, redirect, waf]
updated: 0.3.0
questions: Do I need GateControl? | How do I connect CON10ER with GateControl? | Which license does GateControl need for this? | How do I create the integration token? | What happens when I disconnect?
---

## What GateControl does {#was}

**GateControl** is the public entrance of your services. It accepts the requests from the internet (HTTPS on port 443 and TCP ports), obtains the certificates and sends every request through a **gateway** to the right container.

This is the way of a request:

1. The browser asks for `shop.example.de`. The DNS record points to the public IP of **GateControl**.
2. GateControl ends HTTPS with its certificate for this hostname.
3. GateControl passes the request to the **gateway** of the host the stack runs on.
4. The gateway finds the container in the project network and hands it the request.

You manage all of this in CON10ER. In GateControl you only set the protection, for example the login method of the route login.

## Without GateControl {#ohne}

GateControl is **optional**. Without it your services are only reachable internally: in the project network, through published ports or through a reverse proxy of your own (see [CON10ER behind a reverse proxy](hb:betrieb/reverse-proxy)). Domains you create in CON10ER stay stored. As soon as you connect GateControl, CON10ER creates the routes. [Open in CON10ER: GateControl](app:/domains/gatecontrol)

## Requirements {#voraussetzungen}

- A **GateControl server** with a fixed public IP, reachable over HTTPS, for example `https://gc.example.de`.
- An **edition** of GateControl with API tokens, HTTP routes and TCP routes (see [License](#lizenz)).
- In CON10ER the permission **proxy:manage** for the whole installation. **proxy:read** is enough to look.
- Later, a gateway on every host whose services should be public (see [Gateway per host](hb:gatecontrol/gateway)).

One CON10ER installation connects to exactly **one** GateControl. One GateControl can serve several CON10ER installations; each one only sees its own routes and gateways.

## License in GateControl {#lizenz}

CON10ER uses the license values GateControl has anyway. The card **License in GateControl** shows them:

| Value | For |
|---|---|
| API tokens | without them there is no integration token |
| HTTP routes | every domain and every path route |
| TCP routes | services without HTTP, such as MQTT or SSH |
| Container gateways | every gateway counts as a gateway in GateControl |
| Route login, WAF | only when you use them |

When a value is used up, GateControl does not create new routes. CON10ER then shows `license_limit` at the route.

## Creating the integration token {#token}

1. Sign in to GateControl as an administrator.
2. Open **API tokens** and create a new token.
3. Choose the permission **CON10ER integration** (scope `integration`). A token with full access works too, but is meant for tests only.
4. Copy the token. It starts with `gc_` and is shown only once.

On the first connection the token binds itself to **this** CON10ER installation. Another installation cannot use it afterwards. For a second installation you create a second token.

## Connecting {#verbinden}

1. Open **Domains › GateControl**. [Open in CON10ER: GateControl](app:/domains/gatecontrol)
2. Enter the **server URL**, for example `https://gc.example.de`, and paste the **integration token**.
3. Optional: give the installation a name. Without one CON10ER uses the host name of the public URL.
4. Click **Test connection**. CON10ER checks reachability, version and license without storing anything.
5. Click **Connect**. CON10ER registers the installation and stores the token encrypted. It is never shown again.

The connection card then shows the public IP of GateControl, the version, the last sync and the short name of this installation (for example `c10-7f3a`). You find the routes under this name in GateControl, too.

You swap the token with **Replace**, for example after renewing it in GateControl.

## Sync {#abgleich}

CON10ER syncs the routes right away when you create or change a domain, and every minute in addition. **Sync now** starts a sync by hand.

Routes CON10ER creates belong to CON10ER. In GateControl their **target, domain, ports and on/off are locked**. That way nobody changes something there by accident that CON10ER would overwrite at the next sync. The **protection** (route login, WAF, geo filter, rate limit), on the other hand, you set in GateControl; CON10ER only shows it.

If a hostname or TCP port exists in GateControl already, CON10ER does not create the route. That is a **conflict** (see [Problems and conflicts](hb:gatecontrol/probleme#konflikt)).

## Defaults for new routes {#standards}

On the tab **GateControl** you decide what applies to new routes:

- **Redirect HTTP to HTTPS:** whoever calls `http://` ends up on `https://`.
- **HSTS:** browsers remember that the site only works over HTTPS.
- **WAF for public routes:** the web application firewall of GateControl filters attacks. This only works if your edition includes the WAF; otherwise it says “Feature of GateControl Pro”.

You can change this per route in the route dialog (see [Domains by hand](hb:domains/routen#schutz)).

## Access log {#log}

At the bottom of the tab is the **access log from GateControl**. It only shows requests to routes of this installation: time, status, hostname and target. A `401` usually comes from the route login, a `502` from a gateway that is offline or from a container that is not running.

## Disconnecting {#trennen}

**Disconnect** ends the connection. CON10ER asks first:

- With **clean up** (default) CON10ER first removes its routes and gateways in GateControl and the gateway containers on the hosts.
- Without clean up everything stays in GateControl until you delete it there yourself.

Either way your domains stay stored in CON10ER, and the token is deleted. Afterwards your services are only reachable internally. If you connect again later, even with a new token, CON10ER creates everything again.
