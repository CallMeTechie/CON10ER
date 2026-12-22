---
title: Second name server
summary: Connect a second name server by zone transfer (AXFR) with TSIG, use NOTIFY and check that the serial matches – with a BIND example.
order: 50
related: [dns/dns-server, dns/delegation, dns/probleme]
open_in: /domains/dns
open_in_label: Domains › DNS & certificates
keywords: [secondary, second name server, axfr, zone transfer, tsig, notify, bind, knot, nsd, redundancy, serial]
updated: 0.3.0
---

With only one name server your zone is gone as soon as the server fails or restarts. A **second name server** in another network copies the zone and keeps answering. For a delegated subdomain it is optional but recommended; for a whole domain the registry requires two.

## Why and which server? {#warum}

A cheap second VPS at another provider or in another data centre works well, as does a **secondary DNS service** (many providers offer one). The second server fetches the zone from CON10ER by **zone transfer (AXFR)** and stays current through **NOTIFY**.

## Setting it up {#einrichten}

1. In step 5 of the wizard or in the zone card under **3 · Second name server**, enter the **name** (e.g. `ns2.apps.example.de`) and the **IP addresses** of the second server. Only these addresses may transfer the zone. Tenants enter public addresses; addresses in the network of the server are for the operator only.
2. Keep **Protect with a TSIG key** switched on. A transfer then needs the key `con10er-axfr.<zone>` (HMAC-SHA256) in addition to the address.
3. Set up the second server (example below). CON10ER shows the key only on request with **Show key**; that is recorded in the audit log.
4. Add the second NS record at the provider (`apps NS ns2.apps.example.de.`) and, if the name lies inside the zone, its glue records.

## BIND as second server {#bind}

```text /etc/bind/named.conf.local
key "con10er-axfr.apps.example.de" {
  algorithm hmac-sha256;
  secret "…key from CON10ER…";
};

zone "apps.example.de" {
  type secondary;
  primaries { 203.0.113.10 key con10er-axfr.apps.example.de; };
};
```

Then run `named-checkconf` and `rndc reload`. With Knot DNS or NSD the counterpart is `remote`/`acl` with the same key. Older BIND versions write `type slave;` and `masters`.

## TSIG {#tsig}

TSIG signs every message between the two servers with a shared key. Without a key, anyone who can spoof or take over an allowed IP could fetch the zone. CON10ER only uses modern algorithms (HMAC-SHA256/384/512) and generates the key itself; it is stored encrypted in the database. Updating `_acme-challenge` uses a **separate** key that may not transfer.

## NOTIFY {#notify}

When the zone changes, CON10ER raises the serial and sends the second server a **NOTIFY** – it then fetches the new version at once instead of after the refresh time (1 hour). With NOTIFY off, the second server syncs after the refresh time.

## Checking {#pruefen}

**Test** in the wizard sends a NOTIFY, asks the second server for the serial of the zone and shows the last successful transfer. “Serial matches” means the second server has the current state. In the last step CON10ER also checks that a transfer without key from a foreign address is refused.
