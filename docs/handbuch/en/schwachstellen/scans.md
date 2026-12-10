---
title: Vulnerability scans
summary: Check images for known security holes with Grype or Trivy – one by one, after every deploy or on a schedule.
order: 10
runtimes: [docker]
related: [schwachstellen/richtlinien, schwachstellen/ausnahmen, schwachstellen/image-updates, betrieb/zeitplaene]
open_in: /scans
open_in_label: Vulnerabilities
keywords: [scan, vulnerability, cve, grype, trivy, security hole, critical, high, finding, fix]
updated: 0.2.0
questions: Which critical vulnerabilities do my images have? | How often should I scan?
---

A **scan** compares the packages in an image with databases of known security holes (CVEs). The result are **findings** with a severity and, if available, the version with a fix.

## How a scan runs {#ablauf}

The scanner (Grype or Trivy) runs as a short-lived container on the host the image lives on. The image isn't transferred. The scanner's database lives in a cache volume so that not every scan loads everything again.

## Start scans {#starten}

- **One by one:** click **Scan** on the image or container.
- **After every deploy:** switch on “Scan after deploy” in the host's scan settings.
- **Regularly:** with a schedule of the type “Vulnerability scan”, for example all images at night.

## Read the results {#ergebnisse}

Under **Vulnerabilities** you see the latest results per image. The number in the sidebar counts critical holes. Filters help: minimum severity, only with a fix, search for CVE or package.

> [!TIP]
> Focus on **Critical and High with a fix**. You usually fix them with a newer image tag, see [Image updates](hb:schwachstellen/image-updates).

## Good to know {#hinweise}

- If the agent runs with `CON10ER_AGENT_DENY_PRIVILEGED=true`, scans fail there: the scanner needs the Docker socket.
- Old results are deleted after `CON10ER_SCAN_RETENTION_DAYS`; the newest per image stays.
