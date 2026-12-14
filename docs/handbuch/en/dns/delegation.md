---
title: What is DNS delegation?
summary: How names such as shop.example.de turn into an IP, what a zone is and how you hand part of your domain to CON10ER with an NS record.
order: 10
related: [dns/weg-waehlen, dns/dns-server, dns/probleme]
keywords: [dns, delegation, ns, name server, zone, subdomain, glue, ttl, resolver, authoritative]
updated: 0.3.0
---

For someone to reach your project at `shop.apps.example.de`, their computer first has to learn which IP address is behind the name. That is the job of **DNS** (Domain Name System). This chapter explains the terms you meet in the “Set up DNS” wizard. You don't need to memorise any of it, but it helps when a check does not turn green.

## How a name is resolved {#namen}

The browser does not ask every server in the world itself; it asks a **resolver**: usually the router, the internet provider or a public service such as `1.1.1.1` (Cloudflare), `8.8.8.8` (Google), `9.9.9.9` (Quad9) or OpenDNS. The resolver works its way down:

1. The **root servers** know who is in charge of `.de`.
2. The `.de` servers (run by DENIC) know which **name servers** are in charge of `example.de` – you set that at your registrar.
3. Those name servers know the records of `example.de`, such as `www` or `mail`.

A name server that holds the final answer for a name is called **authoritative**. The resolver remembers every answer for a while (see [TTL](#ttl)).

## Zones and delegation {#delegation}

A **zone** is the part of the name space a set of name servers answers for. `example.de` is a zone. Its owner can hand part of it over: with an **NS record** the zone `example.de` says “for `apps.example.de` and everything below, please ask these other name servers”. That is called **delegation**.

This is exactly what you do when CON10ER becomes your DNS server: at your current provider you enter in the zone `example.de` that `apps.example.de` is answered by `ns1.apps.example.de` – and `ns1.apps.example.de` is your CON10ER server.

```text Example in the zone example.de
apps.example.de.      NS    ns1.apps.example.de.
ns1.apps.example.de.  A     203.0.113.10
```

## Why a subdomain? {#subdomain}

You can give the whole domain to CON10ER, but we recommend a **subdomain** such as `apps`, `svc` or `cloud`:

- Your website, e-mail (MX records) and everything else under `example.de` stay with your current provider and keep working whatever happens to CON10ER.
- If the server fails, only the project names under `apps.example.de` are affected.
- For a whole domain, registries such as DENIC require at least **two name servers** in different networks. With a subdomain you are free; a second name server is still recommended, see [Second name server](hb:dns/zweiter-nameserver).

## Glue records {#glue}

There is a chicken-and-egg problem: the name server `ns1.apps.example.de` lies inside the very zone it is supposed to answer. A resolver cannot ask it for its own address. So you also enter the address of `ns1.apps.example.de` in the parent zone (A for IPv4, AAAA for IPv6). These addresses are called **glue**. At most providers they are plain A and AAAA records; a dedicated “glue” field is only needed for the name servers of a whole domain at the registrar.

## TTL and caching {#ttl}

Every record has a **TTL** (time to live) in seconds. That is how long a resolver may keep an answer without asking again. “Does not exist” is cached too, usually for the time given in the SOA record.

That is why new records are not visible everywhere at once: if a resolver learnt “does not exist” or an old value shortly before, it sticks to it until the TTL runs out. The live check in the wizard therefore shows which resolvers already see the record (“visible at 3 of 5”) and **by when at the latest** all of them do. CON10ER uses short TTLs (300 seconds) for its own records so that changes arrive quickly.

> [!TIP]
> Set the TTL of the new records at your provider to 300 seconds. You can raise it later.
