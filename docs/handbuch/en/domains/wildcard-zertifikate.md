---
title: Wildcard certificates
summary: One certificate for *.example.com and example.com via DNS-01 for CON10ER Edge – via the API of your provider, zone in CON10ER DNS, your own DNS server via RFC 2136 or a CNAME delegation at the provider, with live check and troubleshooting.
order: 43
related: [domains/edge, dns/dns-server, dns/wildcard, domains/eingang]
open_in: /domains/dns/wildcard
open_in_label: Domains › DNS & certificates › Wildcard
keywords: [wildcard, wildcard certificate, dns-01, api, ovh, acme, lets encrypt, _acme-challenge, cname, delegation, rfc 2136, nsupdate, tsig, bind, knot, powerdns, inwx, pro, licence]
updated: 0.11.0
questions: How do I get a wildcard certificate? | How does it work via the API of OVH, Hetzner or Cloudflare? | What do I enter at the provider for the CNAME delegation? | How do I set up RFC 2136 with TSIG? | Why does my wildcard certificate stay "waiting"?
---

A wildcard certificate is valid for every name directly below a domain: `*.example.com` covers `shop.example.com` and `cloud.example.com`, and CON10ER adds `example.com` itself. It saves issuances at Let’s Encrypt and does not reveal host names in the public certificate logs. Routes of CON10ER Edge below the domain use the wildcard certificate automatically and need no certificate of their own. Names two levels deeper (`a.b.example.com`) are not covered; they keep getting their own certificate.

Wildcard certificates are part of the **Pro** edition and work only with **CON10ER Edge** as entrance. Let’s Encrypt issues them only with the **DNS-01** challenge: CON10ER must be able to set a TXT record `_acme-challenge.example.com`.

## Choosing the way {#wege}

Open **Domains › DNS & certificates** and click **Set up wildcard** on the right, or pick a zone below under **Zones and wildcards**. [Open in CON10ER: Wildcard](app:/domains/dns/wildcard)

| Way | When | What you do |
|---|---|---|
| **At the provider via API** | The zone lives at Cloudflare, Hetzner, INWX, IONOS, OVH or deSEC. | Store an API access once. CON10ER sets the TXT record itself and removes it again. |
| **Zone in CON10ER DNS** | The domain lies in a zone CON10ER is the DNS server for (e.g. `apps.example.com`). | Nothing. CON10ER sets the TXT record directly in its own zone. |
| **Your DNS server: RFC 2136** | The zone lives on your DNS server (BIND, Knot, PowerDNS …). | Create a TSIG key that may only change `_acme-challenge` and enter it in CON10ER. |
| **Zone at the provider: CNAME delegation** | The zone lives at a provider CON10ER has no API connection for (e.g. Strato), or you do not want to give CON10ER an access, and CON10ER has a zone of its own. | Enter one CNAME at the provider. CON10ER needs no API token of the provider. |

## At the provider via API {#anbieter-api}

1. Choose the domain, e.g. `example.com`, and the way **At the provider via API**.
2. Check the **zone at the provider**. For `shop.example.com` it is usually `example.com`. CON10ER recognises the provider by the name servers.
3. Enter the API access and click **Check and save access**. [API token](hb:dns/wildcard#token) says where to get it; for OVH a service account is best, see [OVH](hb:dns/wildcard#ovh). If you have already set up the zone with an access, CON10ER uses that one.
4. The **live check** sets a test record, waits until all name servers of the zone show it and removes it again. If something is missing, you see exactly what: the access, the zone in the account or a right. “Pending” only means that the provider needs a moment.
5. Click **Get certificate now** or **Automatically later**.

CON10ER only writes TXT records at `_acme-challenge.<domain>`. Other TXT records at this name, for example of a second server, stay untouched. CON10ER asks Let’s Encrypt only when all reachable name servers of the zone show the record; otherwise it gives up after 3 minutes and tries again later.

The access belongs to the zone and also serves the [wildcard records](hb:dns/wildcard) (A and AAAA). CON10ER stores it encrypted and never shows it again. If you change the provider of the zone, CON10ER deletes the old access.

## Zone in CON10ER DNS {#con10er-dns}

1. Choose the domain, e.g. `apps.example.com`, and the way **Zone in CON10ER DNS**.
2. The live check shows whether CON10ER’s DNS server is listening, whether the zone is delegated and whether a test TXT arrives at 1.1.1.1, 8.8.8.8, 9.9.9.9 and OpenDNS.
3. Click **Get certificate now** or **Automatically later**.

If the zone has a second name server, it does not know the short-lived TXT record. If Let’s Encrypt asks it, the validation fails; CON10ER tries again later. In that case use RFC 2136 on the second server or do without the second name server for this zone.

## CNAME delegation at the provider {#cname}

The zone stays at your provider, and so does the token. You only redirect the name of the challenge into a zone of CON10ER:

```
_acme-challenge.example.com.  300  IN  CNAME  example-com.acme.apps.example.com.
```

CON10ER shows the target exactly like this (the dots of the domain become dashes, followed by `acme.` and your CON10ER zone). **Copy** takes the record over.

1. Choose the domain, e.g. `example.com`, and the way **Zone at the provider: CNAME delegation**. With several zones in CON10ER DNS you choose the target zone.
2. Enter the CNAME at the provider. At INWX: **Nameserver › example.com › Add record**, type `CNAME`, name `_acme-challenge`, target as shown, TTL 300. Other providers often call the field “host” or “subdomain”.
3. The **live check** (every 30 seconds) asks 1.1.1.1, 8.8.8.8, 9.9.9.9, OpenDNS and the provider’s name server for the CNAME and sends a test TXT through the delegation (“Probe arrives”).
4. Click **Get certificate now** or **Automatically later**. With “Automatically later” CON10ER waits until the CNAME is visible and only then asks Let’s Encrypt.

If there is still an old TXT record at `_acme-challenge.example.com`, delete it: a name with a CNAME must not have other records.

## RFC 2136 with TSIG {#rfc2136}

By dynamic update (RFC 2136) CON10ER writes only the TXT record `_acme-challenge.<domain>` and removes it again after the validation. Create a key of its own for this and give it only this right.

Example for BIND:

```
key "acme-con10er" {
  algorithm hmac-sha256;
  secret "<base64 secret, e.g. from tsig-keygen acme-con10er>";
};
zone "example.com" {
  type primary;
  file "/var/lib/bind/example.com.db";
  update-policy { grant acme-con10er name _acme-challenge.example.com. TXT; };
};
```

In CON10ER you enter: **DNS server** (name or IP, port 53 unless given), optionally the **zone** (empty: CON10ER asks the server for the SOA), **TSIG key name**, **algorithm** (hmac-sha256, -sha384 or -sha512) and the **secret**. CON10ER stores the secret encrypted; it appears neither in the interface nor in the audit log. When changing, leave the field empty to keep it.

The live check makes a real test update: responsible zone (SOA), update with TSIG, test record visible on the server, test record removed again. Before Let’s Encrypt validates, CON10ER waits until the record is visible on the given server.

## Renewal and status {#erneuerung}

CON10ER renews a wildcard certificate when less than 30 days are left. If that fails, it waits longer between attempts (10 minutes, then up to 12 hours) and sends the notification “certificate not issued”; with less than 14 days left, “certificate expires” follows. A certificate that is still valid stays in use meanwhile.

Under **Zones and wildcards** you see per zone: “being set up” (way chosen, not switched on yet), “waiting to be issued”, “*.apps valid until …” or “Error getting it”. In the domain overview, routes below the wildcard show the wildcard certificate. When a wildcard certificate has less than 7 days left, Edge gets certificates of their own for the routes below it again (HTTP-01), so nothing breaks.

## Without a Pro licence {#lizenz}

Without a Pro licence you cannot set up or obtain new wildcard certificates. Existing certificates keep serving until they expire but are not renewed. About a week before expiry, the routes below get certificates of their own again via HTTP-01 (port 80 must be reachable for that). You can remove a wildcard certificate at any time.

## With GateControl as entrance {#gatecontrol}

GateControl gets certificates per host name via HTTP-01. Wildcard certificates via DNS-01 would need the GateControl extension “DNS-01 for route zones”, which does not exist yet. You can prepare the way in CON10ER already; CON10ER gets the certificate as soon as CON10ER Edge is the entrance (**Domains › Entrance**).

## With the assistant {#assistent}

You store the API access of the provider yourself; the assistant never sees it. The assistant reads with `wildcard_list` and checks with `wildcard_check`. `wildcard_create` is a critical step that needs approval; for the CNAME delegation it then plans a step for you (“Enter the CNAME at INWX …”) and continues once the CNAME is visible. You enter a TSIG secret yourself in a form; the assistant never sees it.

## Troubleshooting {#probleme}

| Message | Cause and fix |
|---|---|
| “Access valid” with an error | Key wrong, expired or deleted. Create a new access and enter it with **Change access**. |
| “Zone … in the account” with an error | The access belongs to another account, or the zone has another name at the provider. |
| “Rights for the zone” with an error | The access lacks the right named there. For an OVH service account allow the action it names in the policy; for the three keys create new ones with the link in CON10ER. |
| “No CNAME in the way” with an error | There is still a CNAME of an earlier delegation at `_acme-challenge`. Delete it at the provider. |
| “the CNAME … is not visible yet” | The record is missing or old answers are still cached (TTL). Check the record, wait a few minutes. |
| “the CNAME … points to … instead of …” | Typo in the target or an old record. Take the target over again with **Copy**. |
| “the DNS server rejects the TSIG key” / NOTAUTH | Key name, algorithm or secret do not match the server. |
| REFUSED | The key may not change the name: check `update-policy` (name `_acme-challenge.<domain>.`, type TXT). |
| “CON10ER’s DNS server is not listening on port 53” | Port 53 in use or `CON10ER_DNS=off`; see [CON10ER as DNS server](hb:dns/dns-server). |
| “the zone … is not delegated to CON10ER yet” | NS and glue records at the parent zone are missing; see [What is DNS delegation?](hb:dns/delegation). |
| “TXT record _acme-challenge not found or wrong” | Let’s Encrypt does not see the record, e.g. a second name server without it. |
| “rate limit of the CA reached” | Too many attempts; CON10ER waits longer automatically. |
