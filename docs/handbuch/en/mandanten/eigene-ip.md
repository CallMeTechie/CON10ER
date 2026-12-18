---
title: Own IP per tenant
summary: A tenant can get its own public IP addresses. You set them up on the operating system; CON10ER shows how and checks them.
order: 30
related: [mandanten/verwalten, dns/weg-waehlen, betrieb/reverse-proxy]
open_in: /settings/server/network
open_in_label: Network
keywords: [own ip, ip address, ipv4, ipv6, netplan, ifupdown, interface, purchased ip, failover ip]
updated: 0.4.0
---

Without an own IP all tenants use the IP address of the CON10ER server. With the Provider edition every tenant can get its own addresses: IPv4 addresses purchased from your server provider or addresses from the server's IPv6 network (/64). With the own ingress CON10ER Edge the routes of a tenant then answer only on its IP, and its DNS zones point to it.

## Assign an address {#zuordnen}

Under **Settings › Server › Network** you see every address CON10ER finds on the server's interfaces, with family and interface. In the column **Tenant** you assign an address to a tenant. An address belongs to at most one tenant.

## Set up a purchased IP {#einrichten}

CON10ER does not change the operating system. Under **Set up a purchased IP** you enter the address and choose the tenant. CON10ER then shows the matching configuration – for Ubuntu (netplan), Debian (ifupdown) or your provider's console – and checks every 10 seconds whether the address has arrived on the interface:

```
netplan try     # rolls the change back after 120 s if the connection breaks
netplan apply
```

## Check {#pruefung}

**on the interface** means the operating system knows the address. **missing on the interface** means it is assigned but not set up yet – the tenant then shows **Check**. Whether CON10ER Edge answers on port 80/443 of the address is shown in the column **Port 80/443** once Edge is the entrance (see [CON10ER Edge](hb:domains/edge#ips)).
