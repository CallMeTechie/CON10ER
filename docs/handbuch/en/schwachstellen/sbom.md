---
title: SBOM & licences
summary: Bill of materials of all packages in the images of a stack, export as SPDX 2.3 and CycloneDX 1.6, with notes on licences such as AGPL, SSPL or RSAL.
order: 64
runtimes: [docker]
related: [schwachstellen/scanner-module, schwachstellen/export]
open_in: /scans?tab=sbom
open_in_label: Vulnerabilities › SBOM & licences
keywords: [sbom, software bill of materials, spdx, cyclonedx, licence, license, agpl, sspl, rsal, busl, licence check]
updated: 0.9.0
questions: How do I get an SBOM of my images? | Which licences are in my stack? | Is AGPL a problem?
---

**SBOM & licences** lists all packages of the images of a stack (or of a single image) with version, type and licence. It is a [scanner module](hb:schwachstellen/scanner-module).

## How it is made {#wie}

Trivy (the same pinned version as for the image scan) reads the image from the host and returns the packages as CycloneDX. CON10ER stores name, version, type, purl and licences and writes both export formats itself, so they show the same data:

- **SPDX 2.3** (JSON)
- **CycloneDX 1.6** (JSON)

The list is also available as CSV, JSON and Markdown.

## Licences {#lizenzen}

The overview groups licences into families (MIT, GPL, Apache, BSD, LGPL, other free, none given). Licences that need a look are listed with a note:

- **AGPL:** no action needed when used unchanged; whoever offers a modified version to third parties over a network must provide its source code.
- **SSPL, RSAL (Redis):** not open-source licences; usually fine for running in your own stack, do not resell as a service to third parties.
- **BUSL, Elastic, Commons Clause, CC-BY-NC:** read the vendor's usage limits.

GPL in operating system packages is common and only a note. The notes are **no legal advice**.

## Limits {#grenzen}

- Packages Trivy knows are found (distributions and language packages). Self-compiled programs without package data are missing; a licence from the label `org.opencontainers.image.licenses` is added.
