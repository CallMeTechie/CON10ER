---
title: External scan
summary: Checks your domains from outside – TLS, certificate, open ports, security headers, redirect to HTTPS – and grades them from A+ to F.
order: 66
runtimes: [docker, podman, swarm, kubernetes]
related: [schwachstellen/scanner-module, domains/routen, schwachstellen/kubernetes-pruefung]
open_in: /scans?tab=external
open_in_label: Vulnerabilities › External
keywords: [external scan, tls, ssl, certificate, expiry, hsts, csp, x-frame-options, referrer-policy, permissions-policy, open ports, docker api 2375, grade, a+, scanning service, txt record, _con10er-verify, scan_external, cnse]
updated: 0.10.0
questions: How does my domain look from outside? | Why does my domain get grade C? | Which domains may CON10ER check? | How do I confirm a domain by DNS? | When does CON10ER warn about an expiring certificate?
---

The **external scan** is a [scanner module](hb:schwachstellen/scanner-module). It checks how your domains look **from the internet** and gives each a **grade from A+ to F**.

## What it checks {#pruefungen}

- **TLS:** which versions the server accepts (TLS 1.0 to 1.3), weak cipher suites (without forward secrecy, CBC with SHA-1, 3DES, RC4), OCSP stapling.
- **Certificate:** issuer, chain (trusted, complete), name match, expiry date, key size.
- **Ports:** 21, 22, 23, 25, 80, 443, 2375, 2376, 3306, 5432, 6379, 8080, 8443, 9090, 9100, 27017 (TCP). **Critical** are the Docker API (2375/2376), databases (MySQL, PostgreSQL, Redis, MongoDB) and metrics (Prometheus 9090, node-exporter 9100).
- **HTTP:** redirect from HTTP to HTTPS and the security headers `Strict-Transport-Security` (at least 180 days), `Content-Security-Policy`, `X-Content-Type-Options`, `X-Frame-Options` (or `frame-ancestors` in the CSP), `Referrer-Policy`, `Permissions-Policy`.
- **Banner:** whether the server names its software and version (`Server: nginx/1.18.0`, `X-Powered-By`).

## The grade {#note}

The worst level that applies sets the grade; “Why this grade” lists each one.

| Grade | when |
|---|---|
| **F** | HTTPS not reachable, certificate expired, not valid for the domain or not trusted, Docker API without TLS (2375) open |
| **D** | only TLS 1.0/1.1, Docker API with TLS (2376) open |
| **C** | TLS 1.0 or 1.1 still enabled, a database or metrics port open, RSA key under 2048 bit |
| **B** | weak cipher suites, no redirect to HTTPS, certificate expires in less than 14 days, FTP or Telnet open, three or more security headers missing |
| **A** | none of these |
| **A+** | A, all six headers set and no open port to review (e.g. SSH open to everyone) |

## Which domains {#domains}

Only **your own** domains are checked – never foreign targets:

- Domains CON10ER **manages**: proxy hosts and stack domains of the tenant. They are listed by themselves.
- Other domains after a **DNS confirmation**: “Check another domain” names a TXT record `_con10er-verify.<domain>` with the value `con10er-verify=<token>`. The token belongs to this installation. A record on a parent domain (`_con10er-verify.example.com`) also confirms its subdomains. Then click **Confirm**.

## Where it checks from {#woher}

A self-hosted installation cannot see itself “from outside”. So by default the **CON10ER scanning service** on the internet (con10er.com, Frankfurt) checks: CON10ER sends the domains with the licence key and gets the report back. The service checks only the domains CON10ER sends and accepts only licences with this module. Address: `CON10ER_EXTERNAL_SCAN_URL` (see [configuration](hb:betrieb/konfiguration)).

For networks without internet or for tests the operator chooses **“From this server (not from outside)”** under [Settings › Server › Scanner modules](app:/settings/server/scan-modules). The CON10ER server then checks itself with the same rules – but firewalls and NAT look different from outside. Every report says where it was checked from.

## When it runs {#wann}

- **Check again** in the report of a domain, or “Scan now › External scan”.
- **Check weekly** per domain: CON10ER checks the domain when the last check is a week old.
- Every **domain check** counts as **one scan** of the quota.

**Notifications:** when a certificate expires in less than 14 days or has expired a message is sent (`scan.external.certificate`); when the grade gets worse, too (`scan.external.grade`) – once per change.

## The assistant {#assistent}

`get_external_scan` reads domains, grades and reports, `scan_external` starts checks as a plan with the price. Adding and confirming domains and switching the weekly check stay with a person.

## Limits {#grenzen}

- The first address of the domain (A/AAAA) is checked; load balancers with different servers may answer differently.
- SSLv3 and SSLv2 are no longer checked; servers that offer only those count as “HTTPS not reachable”.
- The port check is a connection, not a detection of the service; ports outside the list are not checked.
