---
title: Grype or Trivy
summary: The two scanners compared, when to use which and where to set it for the server, a tenant, a host or a single scan.
order: 12
runtimes: [docker]
related: [schwachstellen/funktionsweise, schwachstellen/scans, mandanten/ueberblick, zugriff/audit-log]
open_in: /settings/server/scan-modules?tab=scanner
open_in_label: Settings › Server › Scanner modules › Scanner choice
keywords: [grype, trivy, choose scanner, default scanner, con10er_scanner, tenant scanner, host scanner, comparison, anchore, aqua security]
updated: 0.7.2
questions: Should I use Grype or Trivy? | Where do I set the scanner? | May a tenant choose a different scanner?
---

CON10ER comes with two proven open source scanners: **Grype** by Anchore and **Trivy** by Aqua Security. Both work on the same principle (see [How a vulnerability scan works](hb:schwachstellen/funktionsweise)) but differ in their database and details.

## Comparison {#vergleich}

| | Grype | Trivy |
|---|---|---|
| Vendor | Anchore | Aqua Security |
| Image in CON10ER | `anchore/grype:v0.122.1` | `aquasec/trivy:0.77.0` |
| Database | Grype DB (NVD, GitHub, OSV, distributions) | Trivy DB (NVD, GitHub, OSV, distributions) |
| Database version in the result | yes (build time and schema) | no |
| Identifiers | prefers the source (e.g. `GO-2026-7051`, `GHSA-…`) | prefers CVE numbers (`CVE-…`) |
| Distribution advisories without CVE | rarely | yes, e.g. Debian LTS advisories (`DLA-…`) with severity “Unknown” |
| Updates | checks at every scan | checks when the database is outdated |

Both detect operating system packages (Debian, Ubuntu, Alpine, Red Hat …) and language packages (Go, npm, Python, Java, Ruby, Rust, .NET, PHP).

## Which one to use? {#empfehlung}

- **Grype** is the default: lean, fast, with clear Go and GitHub identifiers and the database version in the result. The right choice for most installations.
- **Trivy** pays off if you already use Trivy in CI (same results in both places), if you want to see distribution advisories that have no CVE yet, or if a policy explicitly requires Trivy.
- **Second opinion:** for an important image you can scan once more with the other scanner. Differences are normal; what both report is certainly relevant.

## Where to set the scanner {#einstellen}

- **Server (operator):** [Settings › Server › Scanner modules › Scanner choice](app:/settings/server/scan-modules?tab=scanner) sets the default scanner for everyone. Without a choice the environment variable `CON10ER_SCANNER` applies (default `grype`). This is also where you allow tenants to choose themselves.
- **Tenant:** if allowed, a tenant administrator chooses a scanner for the tenant's hosts under [Settings › Tenant › Scanner › Scanner choice](app:/settings/tenant/scanning?tab=scanner). Whoever holds `scan:run` for the whole tenant may change it.
- **Host:** under **Hosts › Edit** an administrator can set a scanner for a single host.
- **Single scan:** a click on **Scan** at an image opens a small dialog; “Default” uses the setting, but you can choose Grype or Trivy for this one scan. Schedules and the API (`scanner` in the job) can name it too.

## Which setting applies? {#reihenfolge}

The most specific choice wins:

1. the choice at scan time (dialog, schedule, API),
2. the scanner of the host,
3. the scanner of the tenant – only as long as the operator allows it,
4. the server default,
5. `CON10ER_SCANNER`, otherwise Grype.

If the operator withdraws the permission, the tenant's choice stays stored but no longer applies. Every change is in the [audit log](hb:zugriff/audit-log). Which scanner actually ran is shown on the result page of every scan.

> [!NOTE]
> When you switch the scanner, the first scan on every host downloads its database again (see [What happens on the host](hb:schwachstellen/funktionsweise#auf-dem-host)). Scan policies and exceptions apply to both scanners alike; but note that Trivy often reports the same vulnerability under its CVE number, Grype under the identifier of the source.
