---
title: Vulnerability scans
summary: Check images for known security holes with Grype or Trivy – one by one, after every deploy or on a schedule.
order: 10
runtimes: [docker]
related: [schwachstellen/funktionsweise, schwachstellen/scanner-wahl, schwachstellen/export, schwachstellen/richtlinien, schwachstellen/ausnahmen, betrieb/zeitplaene]
open_in: /scans
open_in_label: Vulnerabilities
keywords: [scan, vulnerability, cve, grype, trivy, security hole, critical, high, finding, fix, choose scanner, export, assessment, nothing to do, act now, ai assessment]
updated: 0.12.0
questions: Do I have to do something after a scan? | What does the AI see of my scans? | Which critical vulnerabilities do my images have? | How often should I scan?
---

A **scan** compares the packages in an image with databases of known security holes (CVEs). The result are **findings** with a severity and, if available, the version with a fix.

## How a scan runs {#ablauf}

The scanner (Grype or Trivy) runs as a short-lived container on the host the image lives on. The image isn't transferred. The scanner's database lives in a cache volume so that not every scan loads everything again. In detail, with an example and the servers contacted: [How a vulnerability scan works](hb:schwachstellen/funktionsweise).

## Start scans {#starten}

- **One by one:** click **Scan** on the image or container. In the dialog you can choose Grype or Trivy for this scan; “Default” uses the setting (see [Grype or Trivy](hb:schwachstellen/scanner-wahl#reihenfolge)).
- **After every deploy:** switch on “Scan after deploy” in the host's scan settings.
- **Regularly:** with a schedule of the type “Vulnerability scan”, for example all images at night.

## Read the results {#ergebnisse}

Under **Vulnerabilities** you see the latest results per image. The number in the sidebar counts critical holes. Filters help: minimum severity, only with a fix, search for CVE or package. How to read the result page and hand the findings on as Markdown, JSON, CSV or SARIF is described in [Read, export and fix results](hb:schwachstellen/export).

> [!TIP]
> Focus on **Critical and High with a fix**. You usually fix them with a newer image tag, see [Image updates](hb:schwachstellen/image-updates).

## Assessment: do I have to do something? {#einordnung}

At the top of every result page you find the **assessment**: “Nothing to do”, “Update soon” or “Act now”, with **Why** and at most three steps as **Recommendation**. The list of scans shows the short result in its own column.

It comes in two layers:

1. **Fixed rules** answer at once and always, even without AI. They look at the severity, available fixes, the age of the scan and the database, whether a container with the image runs, whether it can be reached from outside (domain, open port or host network) and whether there is a newer state under the same tag.
2. **The AI** explains the result for your case if an [AI connection](hb:assistent/ueberblick) is set up. That happens by itself as soon as somebody with the permission `assistant:use` opens a result for the first time. The answer is stored; everybody after that sees it at once. **Assess again** asks once more.

The rules for images, the first that fits applies:

| Situation | Result |
|---|---|
| There is a newer scan, and this state no longer runs | Newer scan available |
| Container runs, critical hole with a fix | **Act now** |
| Container runs, high hole with a fix | Update soon |
| Container runs, critical or high holes, newer state of the image known | Update soon |
| Container runs and can be reached from outside, critical hole without a fix | Check soon |
| The container uses another state than the one scanned | Check soon |
| Container runs, scan older than 30 days or database older than 14 days when scanning | Check soon |
| Container is stopped, critical hole with a fix | Update soon |
| Everything else, for example only holes without a fix | Nothing to do |

If CON10ER does not know whether a container runs or can be reached, it assumes the worse case.

> [!NOTE]
> “Nothing to do” does not mean that the holes are harmless. It means: today there is nothing you can install.

### Exceptions do not count {#einordnung-ausnahmen}

Findings with a valid [exception](hb:schwachstellen/ausnahmen) do not count for the assessment, neither in the rules nor for the AI. The check is the same as when deploying. The card says so openly: “2 findings are excluded by an exception, valid until 31/01/2027.” The date is the earliest one from which a finding counts again. The numbers at the top and the list of findings still show everything.

- **Several names for one image:** if containers on the host use the same image under different names, for example one stack through its own registry, every name needs an exception. Otherwise the finding still counts.
- **New, deleted or expired:** the assessment changes at once. An AI assessment is only valid for exactly the exceptions it was made with.

### What the AI sees and may do {#einordnung-ki}

- **It only gets:** the counts per severity, the at most 15 most important findings in summary (package, identifier, title), the name of the image, the age of the scan and the database, whether the container runs and can be reached from outside, and whether there is a newer state. Never: secrets, environment variables, IP addresses, host names, domains or people.
- **It must not play anything down:** the rules are the floor. CON10ER discards a milder answer, and also claims like “not exploitable”, links and commands. The assessment by fixed rules then stays.
- **Usage:** one request per scan and language, and another one when the excluded findings change. It counts towards the AI connection of the tenant and its monthly limit. When the limit is reached, the rules apply. Scans nobody opens cost nothing.
- **When the situation changes** (container stopped, new state, now reachable from outside), the rules apply again until you click **Assess again**.

Admins switch the automatic assessment off under [Settings › Tenant › Scanner › Scanner choice](app:/settings/tenant/scanning?tab=scanner). The rules and the button **Ask the AI** stay.

If there is something to do, **Fix with assistant** opens the assistant with a prepared question. You send it yourself.

## Good to know {#hinweise}

- If the agent runs with `CON10ER_AGENT_DENY_PRIVILEGED=true`, scans fail there: the scanner needs the Docker socket.
- Old results are deleted after `CON10ER_SCAN_RETENTION_DAYS`; the newest per image stays.
