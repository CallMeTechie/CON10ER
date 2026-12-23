---
title: Exceptions
summary: Take a single finding out of the evaluation with a reason and an expiry date when it can't be exploited in your case.
order: 30
runtimes: [docker]
related: [schwachstellen/richtlinien, schwachstellen/scans, zugriff/audit-log]
open_in: /scans?tab=policies
open_in_label: Vulnerabilities › Policies
keywords: [exception, ignore cve, reason, expiry date, false positive]
updated: 0.12.0
---

Not every vulnerability affects you. If it sits in a part your container never uses, for example, you create an **exception**. Then the finding no longer counts for policies. The [assessment](hb:schwachstellen/scans#einordnung-ausnahmen) of the scan leaves it out as well.

## Add an exception {#anlegen}

1. Open **Vulnerabilities › Policies** and click **Add exception** under **Exceptions**. Or create it right in the deploy dialog at the finding.
2. Enter the **CVE** and the **image**. Without a tag the exception applies to all tags of the image.
3. Optional: the **package**.
4. Write a **reason**, for example “The vulnerability isn't reachable in the container”.
5. Choose an **expiry date**.

> [!TIP]
> Keep the expiry short, for example a month. CON10ER shows expired exceptions as EXPIRED, and the finding counts again.

## Who manages exceptions {#rechte}

Managing exceptions and policies needs the permission `scan:policy`. Every change goes into the audit log.

## Exceptions and false alarms of the modules {#module}

Findings of the [scanner modules](hb:schwachstellen/scanner-module) can be excepted as well – always with a reason and an end date:

- **Configuration:** a rule in a stack, optionally only for one service.
- **Host check:** a check on a host.
- **Secret scan:** a finding as a **false alarm** (e.g. a test key).

These exceptions only apply to the one stack or host. Whoever has `scan:policy` or may scan on the host (`scan:run`), e.g. a tenant's admin, may create them. The AI assistant never creates exceptions or false alarms.

