---
title: How a vulnerability scan works
summary: Explained step by step – from the package inventory and the vulnerability databases to the finding, with limits, network access and an example.
order: 5
runtimes: [docker]
related: [schwachstellen/scans, schwachstellen/scanner-wahl, schwachstellen/export, schwachstellen/ausnahmen]
open_in: /scans
open_in_label: Vulnerabilities
keywords: [vulnerability scan, how does it work, sbom, package inventory, cve, cvss, nvd, osv, github advisory, grype db, trivy db, false positive, fixable, fixed in, backport, go binary, buildinfo]
updated: 0.7.2
questions: How does a scanner find vulnerabilities in an image? | Why does the scan report a vulnerability that cannot be exploited? | Which servers does the scanner contact? | What does “fixable” mean?
---

A vulnerability scan answers a simple question: **Does this image contain software with a known security hole?** It does not look into the running container and does not try any attacks. It takes an inventory and compares it with a list of known vulnerabilities – much like a recall list for cars: does your model from this year have the known problem?

## The process at a glance {#ueberblick}

1. **Inventory:** the scanner lists all software packages in the image with name and version.
2. **Database:** it loads a database of known vulnerabilities (or uses the one loaded before).
3. **Matching:** for each package it checks whether its version lies in an affected range.
4. **Rating:** every match becomes a **finding** with an identifier (CVE, GHSA, GO-…), a severity and – if known – the version with a fix.

CON10ER stores the findings, shows them under **Vulnerabilities** and can [export](hb:schwachstellen/export) them.

## Step 1: The inventory (SBOM) {#inventar}

The list of all packages is called **SBOM** (software bill of materials). The scanner reads it from the files of the image:

- **Operating system packages:** the package database of the distribution, e.g. `/var/lib/dpkg/status` on Debian and Ubuntu, `/lib/apk/db/installed` on Alpine or the RPM database on Red Hat. Packages such as `openssl`, `libc6` or `tzdata` come from there.
- **Go programs:** every Go binary carries its build information (*buildinfo*): the Go version it was built with (e.g. `go1.27.4`) and every module compiled in with its version (e.g. `golang.org/x/net v0.60.0`). The scanner finds it in programs without source code too, e.g. in `/usr/local/bin/docker-compose`.
- **JavaScript (npm):** `package.json` and `package-lock.json` in `node_modules`.
- **Python (pip):** the metadata of installed packages (`*.dist-info`, `*.egg-info`) and lock files.
- **Java, Ruby, Rust, .NET, PHP:** JAR files with their `pom.properties`, `Gemfile.lock`, `Cargo.lock`, `*.deps.json`, `composer.lock`.

> [!NOTE]
> What is not in the bill of materials cannot be rated. A self-compiled C program without a package entry or a Go binary stripped of its build information is invisible to the scanner.

## Step 2: The vulnerability databases {#datenbanken}

Public sources collect known vulnerabilities with the affected versions:

- **NVD** (the US National Vulnerability Database): the CVE numbers with description and CVSS rating.
- **GitHub Security Advisories** (GHSA): vulnerabilities in libraries from npm, PyPI, Go, Maven, RubyGems and others.
- **OSV** and the **Go vulnerability database** (identifiers `GO-2026-…`): exact version ranges for Go modules and the Go standard library (`stdlib`).
- **Distributions:** Debian, Ubuntu, Alpine, Red Hat and others report in which package version of *their* system a vulnerability is fixed – backports included.

**Grype** and **Trivy** each bundle these sources into their own database, rebuilt every day (*Grype DB* and *Trivy DB*). The scanner downloads the database instead of asking online for every package. That is why the bill of materials of your image never leaves the host.

## Step 3: Matching {#abgleich}

For every package the scanner looks for entries with the **same name in the same ecosystem** and checks the **version range**. An example from the Go database:

| Entry | affected | fixed in |
|---|---|---|
| GO-2026-7037 (standard library) | up to 1.26.11 and 1.27.0 to 1.27.4 | 1.26.12, 1.27.5 |

A binary with `go1.27.4` lies in the affected range – a match. One with `go1.26.12` does not. For operating system packages the scanner compares by the rules of the distribution, so that `2.36-9+deb12u7` sorts correctly against `2.36-9+deb12u10`.

## Step 4: Severity {#schweregrad}

The severity usually comes from the **CVSS** score (Common Vulnerability Scoring System, 0 to 10) of the source:

| Severity | CVSS | Meaning |
|---|---|---|
| Critical | 9.0–10 | often exploitable remotely and without sign-in |
| High | 7.0–8.9 | serious, usually with restrictions |
| Medium | 4.0–6.9 | exploitable under special conditions |
| Low | 0.1–3.9 | little impact |
| Negligible | – | rated as insignificant by the distribution |
| Unknown | – | not rated yet (e.g. brand-new reports or plain distribution advisories) |

Distributions sometimes rate differently from the NVD because a vulnerability matters less in the way they build a package. Grype and Trivy then prefer the distribution's rating.

## “Fixable” and “Fixed in” {#behebbar}

**Fixable** means there is a version in which the vulnerability is corrected. It is shown in the column **Fixed in**. If it lists several versions such as `1.26.12, 1.27.5`, the fix exists for several release lines; the one matching the installed version is enough (`1.27.5` for `go1.27.4`).

Without an entry there is no fix (yet). Then all you can do is assess the risk, remove or replace the package – or document a time-limited [exception](hb:schwachstellen/ausnahmen).

## Limits and false positives {#grenzen}

A scan is a quick, good overview, but no proof:

- **Only known vulnerabilities:** what nobody has reported yet, no scanner finds.
- **No runtime analysis:** the scanner does not know whether your program calls the affected function at all. A vulnerability in the HTML parser of `golang.org/x/net` hardly matters for a program that never reads HTML – it is reported all the same.
- **Static and embedded software:** programs without a package entry (built yourself, fetched with `curl`, Go binaries without build information) are missing from the bill of materials.
- **Distribution backports:** Debian or Red Hat often fix vulnerabilities in the *old* version number (`1.2.3-1+deb12u4`). Grype and Trivy know that for operating system packages; for software that only reports its upstream version, a finding may show up despite the fix.
- **Different databases:** Grype and Trivy interpret sources slightly differently. That they do not return exactly the same list is normal.

> [!TIP]
> A finding that cannot be exploited in your case is a *false positive* for you, but not for the scanner. Document the reason as an [exception](hb:schwachstellen/ausnahmen) with an expiry date instead of silently ignoring it.

## What happens on the host {#auf-dem-host}

CON10ER starts the scanner as a **short-lived container** on the host the image lives on (on remote hosts through the agent):

- The image is **not transferred**: the scanner reads it straight from the local Docker through the Docker socket, mounted read-only.
- The scanner images are pinned: `anchore/grype:v0.122.1` and `aquasec/trivy:0.77.0`. If one is missing, the host pulls it at the first scan.
- The database lives in a **cache volume** on the host: `con10er-scan-cache-grype` or `con10er-scan-cache-trivy`. The **first scan** with a scanner downloads it and therefore takes considerably longer; after that it is fast. Plan about 2 GB of space in the volume per scanner.
- After the scan the container is removed. Only the findings are stored in CON10ER.
- Only one scan runs per host at a time because the scans share the cache.

## Which servers the scanner contacts {#netzwerk}

The scanner container needs outgoing HTTPS (port 443) to these addresses:

| Scanner | Purpose | Address |
|---|---|---|
| Grype | database listing and download | `grype.anchore.io` |
| Trivy | database (default) | `mirror.gcr.io` (artifact `aquasec/trivy-db`) |
| Trivy | fallback source of the database | `ghcr.io` (`aquasecurity/trivy-db`) |
| both | scanner image the first time | Docker Hub (`registry-1.docker.io`) |

Grype checks for a newer database at every scan; Trivy only when its database counts as outdated (usually after one day). If the check fails, Grype keeps scanning with the database it has. CON10ER switches off Grype's check for new Grype releases.

> [!WARNING]
> If an agent runs with `CON10ER_AGENT_DENY_PRIVILEGED=true`, it refuses containers with the Docker socket – scans are not possible on that host. Without internet access on the host the first scan fails because the database is missing.

## Example: a finding in a Go binary {#beispiel}

The Grype scan of `ghcr.io/callmetechie/con10er:0.7.1` returned this line among others:

| Severity | Vulnerability | Package | Installed | Fixed in |
|---|---|---|---|---|
| High | GO-2026-7051 | `stdlib` (go-module), in `/usr/local/bin/docker-compose` | `go1.27.4` | `1.27.5` |

How to read it:

1. **Package `stdlib`, type go-module:** this is the Go standard library, compiled into every Go program.
2. **Location `/usr/local/bin/docker-compose`:** the affected program is Docker Compose in the image, not CON10ER itself. The scanner read the version `go1.27.4` from the binary's build information.
3. **Fixed in `1.27.5`:** a binary built with Go 1.27.5 (or 1.26.12) is not affected.
4. **What to do:** rebuild the program with a patched Go – for your own code with `toolchain go1.27.5` in `go.mod` or the build image `golang:1.27.5` – or, for third-party software, update to a release built with it. Then rebuild the image and scan again.

In the same scan Grype reported `golang.org/x/net` in two versions: `v0.60.0` in Docker Compose and `v0.63.0` in the CON10ER server. Every Go binary brings its own modules; that is why the same package can show up several times with different versions. The column **Location** shows which program you have to touch.

> [!TIP]
> The [Markdown export](hb:schwachstellen/export#ki) groups such findings per package and suggests the matching command, e.g. `go get golang.org/x/net@v0.64.0`.
