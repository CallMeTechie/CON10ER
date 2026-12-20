---
title: Scanner modules
summary: Besides the image scan there are six checks you can book – what they cost, how quotas count and who unlocks them for whom.
order: 60
runtimes: [docker, podman, swarm, kubernetes]
related: [schwachstellen/secret-scan, schwachstellen/konfiguration, schwachstellen/host-check, schwachstellen/sbom, schwachstellen/kubernetes-pruefung, schwachstellen/externer-scan, schwachstellen/richtlinien, lizenz/eintragen]
open_in: /settings/server/scan-modules
open_in_label: Settings › Server › Scanner modules
keywords: [scanner modules, book module, quota, scan pack, flat rate, per scan, billing, tenant prices, overdraft, not checked, scan_secrets, scan_config, scan_host_cis, scan_sbom, scan_k8s, scan_external, add-on, add-on key, cnss, cnsc, cnsh, cnsb, cnsk, cnse]
updated: 0.10.0
questions: Which scanner modules are there? | What happens when the quota is empty? | How do I pass modules on to tenants? | Where do I enter an add-on key? | What does a scan of the assistant cost?
---

The **vulnerability scan of images** (Grype or Trivy) is always included. Six checks come as **scanner modules**:

| Module | Checks | Runs |
|---|---|---|
| [Secret scan](hb:schwachstellen/secret-scan) | passwords, tokens, private keys in compose.yaml, .env and image layers | by hand, by schedule, on every deploy (stack files) |
| [Configuration check](hb:schwachstellen/konfiguration) | risky settings in compose stacks | by hand, by schedule, on every deploy |
| [Host check](hb:schwachstellen/host-check) | the Docker host against the CIS Docker Benchmark | by hand, weekly by schedule |
| [SBOM & licences](hb:schwachstellen/sbom) | packages and licences of the images | by hand, by schedule |
| [Kubernetes check](hb:schwachstellen/kubernetes-pruefung) | RBAC, pod security, NetworkPolicies, limits, images and secrets of a cluster (read-only) | by hand, by schedule, after every manifest |
| [External scan](hb:schwachstellen/externer-scan) | TLS, certificate, open ports and security headers of your domains from outside, grade A+ to F | by hand, weekly per domain |

Counting is per check: a stack, an image or a host for the secret scan, the configuration check, the host check and the SBOM, **one cluster** for the Kubernetes check and **one domain** for the external scan.

## Licence and quota {#lizenz}

A module is unlocked when it is licensed in one of two ways:

- **In the CON10ER licence itself:** per module a switch (`scan_secrets`, `scan_config`, `scan_host_cis`, `scan_sbom`, `scan_k8s`, `scan_external`) and a quota (`…_quota`). Only internal plans do this; the plans of the shop contain no modules.
- **As an add-on with its own key:** every module is sold on its own in the CON10ER shop – as a **pack** (100 scans, 50 for the host check, 25 checks for the Kubernetes check, 50 domain checks for the external scan, 12 months), as a **flat rate** (unlimited, yearly) or as a free **grant** of the vendor. SBOM & licences comes only as a flat rate. The key starts with `CNSS` (secret scan), `CNSC` (configuration check), `CNSH` (host check), `CNSB` (SBOM & licences), `CNSK` (Kubernetes check) or `CNSE` (external scan).

A quota of −1 means **flat rate** (unlimited), a number means **scan packs**: that many scans, valid for 12 months. Several packs of the same module add up, as does a pack on top of the quota of the licence.

### Enter an add-on key {#add-on}

Under [Settings › Server › Scanner modules](app:/settings/server/scan-modules) enter the key in the box **Add-on licences** and click **Add** (permissions `tenant:manage` and `settings:manage`, operator tenant only). CON10ER sends the add-on keys along with the CON10ER licence key at every online check of ACTIV.8 and takes the module only from the **signed token** of the add-on, which it verifies with the public keys of ACTIV.8. A key is stored only when ACTIV.8 confirms it for this installation; otherwise CON10ER says why (unknown, expired, blocked, already active on another installation, already included in the plan).

- Add-ons need a CON10ER licence key that is **checked online**. They cannot be checked with an offline licence file.
- The table shows per add-on its source ("Own key", "Included in the licence", "With the lifetime licence"), status, quota and term. The cards at the top carry the note **Add-on** when a module comes (also) from an add-on.
- If ACTIV.8 cannot be reached, an add-on keeps working like the licence until its token expires and then for 14 days of grace. If the CON10ER licence is invalid or expired, the add-ons are off too.
- **Remove** releases the key for this installation at ACTIV.8 and deletes it (audit `license.addon.remove`). Removing the CON10ER licence releases all add-on keys as well.

CON10ER counts every scan itself – the scans of all tenants together against the quota of the installation. At **80 %** and **100 %** a notification is sent (`scan.module.quota`).

## When the quota is empty {#leer}

- **Scans by hand, by schedule and by the assistant** no longer start.
- **Checks on deploy** continue up to **+10 %** ("overdraft", marked in the export). Then the deploy goes on **without this check**, with the note "not checked" in the log and a notification (`scan.module.unchecked`).
- Under [Settings › Server › Scanner modules](app:/settings/server/scan-modules) the operator can also let deploys go on without a check at once.
- A scan policy with **"Do not deploy without a check"** blocks instead (see [Scan policies](hb:schwachstellen/richtlinien#module)).

## Unlock for tenants (operator) {#betreiber}

Under **Settings › Server › Scanner modules** you set per tenant and module how it may be used:

- **free** – the tenant books without paying,
- **flat rate** – price per month,
- **per scan** – price per scan,
- **no access** – the tenant does not see the module as a tab, only greyed out in the settings.

You can only pass on what your licence or an add-on contains. Your own tenant uses all modules of the licence without booking and free of charge. The **template for new tenants** gives new tenants offers; nothing is booked by that.

For your invoices you export per month **bookings, flat rates and single scans per tenant** as CSV or JSON. CON10ER collects no money. A flat rate counts fully in a month in which the module was booked.

## Booking (tenant) {#buchen}

Under [Settings › Tenant › Scanner](app:/settings/tenant/scanning) a tenant sees the modules offered, with price, booking and usage of the month:

- **Book** takes effect at once, needs the permission `scan:book` (tenant admins) and a confirmation of the price; the booking is written to the audit log.
- **Cancel** takes effect at the end of the month; results stay readable.
- For modules **per scan** you set a monthly **cap**. Once reached, only the checks on deploy run (at no further cost).

CON10ER shows the price before every paid scan.

## The assistant {#assistent}

The assistant starts booked modules (`scan_secrets`, `scan_config`, `scan_host`, `scan_sbom`, `scan_k8s`, `scan_external`) as a plan like any other change; the plan says what the scan costs. Each of its scans counts like your own. The **re-check right after its fix** of the same stack is free. The assistant never creates exceptions or false alarms – a person decides those.

## Limits {#grenzen}

- ACTIV.8 does not take usage reports (yet): CON10ER counts locally and takes the quota of the licence as the cap for 12 months from when the quota first appeared.
- Reselling with a margin by providers is not possible yet; the operator sets the prices.
