---
title: Uptime checks
summary: Uptime checks query domains and addresses regularly – HTTP with status code, TCP connection and expiry of the TLS certificate –, optionally also from a second host.
order: 20
related: [monitoring/alarmregeln, monitoring/statusseiten, domains/routen]
open_in: /monitoring/uptime
open_in_label: Monitoring › Uptime
keywords: [uptime, check, reachability, availability, http, tcp, tls, certificate, expiry, ping, response time, incident, probe]
updated: 0.4.0
---

An **uptime check** tests at a fixed interval (default: every 60 seconds) whether a service answers. CON10ER stores response time and result, computes the availability over 30 days and opens an **incident** when something fails.

## Kinds {#arten}

- **HTTP:** requests an address with `http://` or `https://`. A status between 200 and 399 counts as success; under **Expected status** you can set other values, e.g. `200` or `200-299,401`. Optionally the answer must contain a certain text.
- **TCP:** opens a connection to `host:port`, e.g. `mail.example.de:993`.
- **TLS expiry:** reads the certificate of `host:port` (default 443) and reports **expiring soon** when it expires in fewer days than set (default 14).

If the response time is above **Slow from** (default 1000 ms), the check is **slow**.

## Targets {#ziele}

Under **Add check** CON10ER suggests the domains of your routes: one HTTP check and – with HTTPS – one TLS check per domain. You can check any public address though, also the router in the office.

## Second probe {#zweiter-pruefpunkt}

Optionally the agent of a second host checks as well, for example a server in the basement of the office. That tells you whether a service is really down or only CON10ER itself cannot reach the network:

- **unreachable:** every probe fails.
- **partly down:** only one probe cannot reach the target.

The second probe needs an agent of version 0.4.0 or later.

## Protection of internal addresses {#schutz}

Checks must not query internal addresses: private networks (e.g. `10.0.0.0/8`, `192.168.0.0/16`), loopback (`127.0.0.1`, `localhost`) and the metadata addresses of cloud providers (`169.254.169.254`). CON10ER refuses such targets when you create a check and checks again on every run where a name really points to – on the second probe as well.

If you have to check a service in your own network, a **platform administrator** can allow it for exactly this check (**Allow internal addresses**). If someone else changes the target afterwards, the permission ends.

## Incidents {#vorfaelle}

When a check turns **unreachable**, **partly down**, **slow** or **expiring soon**, CON10ER opens an incident; when everything is fine again, it ends. **Incidents** lists ongoing and ended incidents. **Acknowledge** shows that someone takes care: the next escalation step of an alert rule is then skipped.

A check sends no notifications itself – [alert rules](hb:monitoring/alarmregeln) do that, e.g. "Uptime: unreachable".

## Troubleshooting {#fehlersuche}

- **"internal address":** the target lies in a blocked network or the name points there. See [Protection of internal addresses](hb:monitoring/uptime#schutz).
- **"probe not available":** the agent of the second host is not connected or too old. The result of the second probe then does not count.
- **"certificate invalid":** the name does not match the certificate or the chain is incomplete.
