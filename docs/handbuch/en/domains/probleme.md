---
title: When something does not work
summary: Ports 80 and 443 busy, certificate not issued, Let’s Encrypt limits, staging: the most common problems with proxy and certificates and what helps.
order: 40
related: [domains/proxy, domains/zertifikate]
open_in: /domains/proxy
open_in_label: Proxy
keywords: [error, port in use, address already in use, certificate missing, rate limit, too many certificates, staging, 503, 404, 403, dns, firewall]
updated: 0.3.0
questions: The proxy does not start, port in use? | Why do I not get a certificate? | What to do about too many certificates?
---

## Port 80 or 443 is busy {#ports-belegt}

The host’s card shows **Error** with “a port is already in use on the host”. Usually a web server already runs there (nginx, Apache, another proxy) or a container with port 80.

- Find out who holds the port, for example with `ss -ltnp | grep ':80 '` on the host.
- Stop the other service or move its domains into CON10ER.
- Or give the proxy other ports under **Change ports**. HTTP-01 then only works if a router forwards port 80 from outside to the new port.

## The certificate does not arrive {#zertifikat}

If a certificate shows **missing** or **failed**, read the message in the **Note** column. Common causes:

- **DNS does not point to the host:** check with `dig +short your-domain` that the public IP of the host comes out. New records sometimes take a few minutes.
- **Port 80 not reachable from outside** (with HTTP-01): firewall, router or provider block it. Test `http://your-domain/` from another network.
- **No DNS provider for DNS-01:** for wildcards and DNS-01, a zone must be set up under **DNS & certificates**: at the provider with an API token and DNS-01 switched on, or with CON10ER as DNS server.
- **Token without permissions:** the API token must be allowed to read and write the zone.
- **Host without a public IPv4 (DS-Lite, CGNAT):** HTTP-01 cannot reach the host. Set up a [tunnel](hb:domains/tunnel); TLS then ends at Cloudflare and the host needs no certificate.

Once you fixed the cause, click **Reissue** on the certificate, or wait: the proxy retries by itself.

## Let’s Encrypt limits {#rate-limits}

Let’s Encrypt limits how many certificates you may request, for example at most 5 identical certificates per week and a few failed attempts per hour. The message then contains `too many certificates` or `rateLimited`.

- Wait until the limit has passed (the message names the time).
- Use the **staging environment** for trying things out.
- Combine many subdomains into one **wildcard certificate**.

## Staging certificates in the browser {#staging}

With the **staging environment** on, the browser shows a warning because the certificates are not trusted. That is intended. Switch staging off once everything works; the proxy then fetches real certificates.

## The site shows 404, 403 or 503 {#status-codes}

- **404:** there is no domain for this hostname (or path) on this host. Check spelling and proxy host.
- **403:** the IP allow list of the domain does not admit your address. The access log shows “IP not allowed”.
- **503:** the target container is not running or has another name. Check project, service and port of the domain.
- **502:** the container does not answer on the given port, or it speaks HTTPS: then switch on **Target speaks HTTPS**.
