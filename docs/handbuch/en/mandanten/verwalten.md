---
title: Managing tenants
summary: Create tenants, set quotas, assign hosts, invite people and suspend tenants – as platform administrator.
order: 20
related: [mandanten/ueberblick, mandanten/eigene-ip, hosts/agent]
open_in: /settings/server/tenants
open_in_label: Tenants
keywords: [create tenant, quota, assign host, suspend, invite, tenant administrator, licence]
updated: 0.4.0
---

As platform administrator you manage tenants under **Settings › Server › Tenants**.

## Create a tenant {#anlegen}

**Create tenant** asks for the name, optionally a contact address and the **quotas**. The ID (e.g. `kanzlei-weber`) is derived from the name. How many tenants you can create depends on your licence; when the limit is reached CON10ER says so when you create one.

## Quotas {#kontingente}

Per tenant you limit **hosts**, **stacks** and **storage** (0 means unlimited). Storage counts the size of the tenant's backup targets. When a quota would be exceeded, CON10ER refuses with a clear message, for example “The stack quota of the tenant is used up (40 of 40 stacks)”. What exists always stays. **Change quota** on the tenant's page raises it.

## Assign hosts {#hosts}

A host belongs to exactly one tenant. **Assign host** takes a host from another tenant. In doing so

- stacks, schedules, backup policies, routes and the gateway of the host move along,
- role bindings on the host are removed (they belonged to people of the old tenant),
- CON10ER refuses the move while stacks use vault entries (Git source or secrets) or backup policies use backup targets of the old tenant.

The container engine of the CON10ER server itself (“this server”) stays with the default tenant: whoever controls it controls the server.

## People {#personen}

**Invite** adds a person to the tenant, usually first the **tenant administrator** (role administrator in the tenant). They then manage users, groups and roles of their tenant themselves. **Remove** in the same list deletes an account of the tenant; as a platform administrator you can also edit, disable or delete users of a tenant from “All tenants” (`/users/{id}`), the entry goes into the audit log of the tenant. Tenant administrators only see the users of their own tenant.

## View as tenant and suspend {#sperren}

**View as tenant** switches your session into the tenant. **Suspend** stops a tenant: its people can no longer work, its tokens are refused; containers keep running and no data is lost. Only an empty tenant without hosts and users can be deleted.

Every one of these actions is in the audit log – in the platform's log and in the tenant's.
