---
title: Tenants at a glance
summary: Tenants are separate organisations on one CON10ER instance – with their own hosts, stacks, users, domains and audit log.
order: 10
related: [mandanten/verwalten, mandanten/eigene-ip, zugriff/benutzer-und-rollen]
open_in: /settings/server/tenants
open_in_label: Tenants
keywords: [tenant, tenants, organisation, customer, platform, platform administrator, switcher, isolation]
updated: 0.4.0
---

A **tenant** is an organisation on your CON10ER instance, for example a law firm or a bakery you run servers for. Every tenant has its own **hosts, stacks, users, groups, roles, its own vault (Git and registry credentials), backup targets, notifications, schedules, domains, DNS zones, API tokens and its own audit log**. A tenant never sees what belongs to another one.

## Platform administrators {#plattform}

Whoever set up CON10ER is a **platform administrator**: they have a **global binding** with the permission `tenant:manage` and work above all tenants. Only platform administrators

- create tenants, change quotas and suspend tenants,
- add hosts and **assign them** – a host belongs to exactly one tenant,
- hand out own IP addresses and change settings of the whole instance (sign-in, HTTPS, updates, registries, scan policies, AI assistant).

Everybody else works in **their** tenant. An administrator of a tenant manages users, groups, own roles, stacks and backups there, but no hosts.

## The switcher {#umschalter}

At the top of the sidebar you find **Tenant**. Platform administrators choose a tenant there and see CON10ER as it does – with its hosts, stacks and audit log. **All tenants** is the platform view over everything. Everybody else only sees the name of their tenant there.

API tokens are bound to the tenant they were created in. The AI assistant works with its token, too, and so stays in its tenant.

## Existing installations {#bestand}

When updating to 0.4.0 CON10ER creates the tenant **Standard**. All existing hosts, stacks, users and settings belong to it; nothing changes for daily work. Whoever had the role administrator is a platform administrator. You can rename “Standard”.

## Isolation {#trennung}

The server isolates, not the interface: every list and every access is filtered to the active tenant. What belongs to another tenant does not exist for you – the answer is “not found”. Role bindings apply in the whole tenant or on one host of the tenant; **global bindings** (across tenants) are only given by platform administrators.
