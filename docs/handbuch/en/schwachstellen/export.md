---
title: Read, export and fix results
summary: The result page of a scan explained, export as Markdown, JSON, CSV or SARIF, handing over to developers and AI assistants, and the typical fixes.
order: 15
runtimes: [docker]
related: [schwachstellen/funktionsweise, schwachstellen/scans, schwachstellen/ausnahmen, assistent/ueberblick]
open_in: /scans
open_in_label: Vulnerabilities
keywords: [export, markdown, json, csv, sarif, github code scanning, copy for ai, ai, developer, report, fix, go toolchain, base image, update dependencies]
updated: 0.12.0
questions: How do I hand scan results to developers? | How do I load findings into GitHub code scanning? | How do I fix the reported vulnerabilities?
---

A scan is only useful once somebody fixes the findings. The result page shows them clearly; the export takes them to developers, into tickets, into GitHub or straight to an AI assistant.

## The result page {#ergebnisseite}

Under **Vulnerabilities** you open a scan. At the top are the image, host, **scanner with version** and time, below that:

- **Tiles per severity** with the number of findings and how many of them are fixable.
- **Assessment:** whether there is something to do, why and what is recommended, see [Assessment](hb:schwachstellen/scans#einordnung). It is also in the Markdown and JSON export.
- **Facts:** database version (with Grype), duration, who started the scan, image ID, digest and the scanner image used. The digest shows unambiguously which state of the image was scanned.
- **Findings** as a table: severity, identifier (linked to the source), package with type and **location in the image** (e.g. `in /usr/local/bin/docker-compose`), installed version, **Fixed in** and title.

The filters narrow it down: minimum severity, **Only fixable** and a search for identifier, package or title. What the columns mean is explained in [How a vulnerability scan works](hb:schwachstellen/funktionsweise#behebbar).

## Export {#formate}

At the top right, **Export** opens the formats. The file is named after the image and the scan date, e.g. `con10er-0.7.1-scan-2026-12-19.md`:

| Format | For whom | Content |
|---|---|---|
| Markdown | developers, tickets, AI assistants | facts, summary, “How to fix” per package with a command, all findings as a table |
| JSON | scripts and tools | stable schema `con10er.scan-export/v1` with scan, findings and fix suggestions |
| CSV | spreadsheets | one finding per row with a header row, UTF-8 |
| SARIF 2.1.0 | GitHub code scanning and other security tools | one result per finding with severity and location |

When filters are set, **Export: filtered only** appears. Ticked, the export contains only the filtered findings (the summary still counts all of them); otherwise always all. Every export is recorded in the [audit log](hb:zugriff/audit-log) (`scan.export`). Whoever may see the scan may export it (`scan:read` for the host).

## Hand over to developers and AI {#ki}

**Copy for AI** puts the Markdown report on the clipboard. Paste it into an AI assistant, a ticket or a chat. The report is made for this:

- It names image, digest, scanner and database version so that it is clear *what* was checked.
- **How to fix** groups findings by package, version and location, most important first, with a matching command, e.g. `go get golang.org/x/net@v0.64.0 && go mod tidy` or “Go toolchain to ≥ 1.27.5”.
- A short note asks AI assistants to propose concrete changes to the Dockerfile and dependencies and not to invent version numbers.

A possible request to the assistant: “Here is the scan report of our image. Propose the changes to the Dockerfile and go.mod that remove all fixable findings.”

> [!TIP]
> The built-in AI assistant and connected MCP clients fetch the same report with the tool `export_scan_report` – you don't need to copy anything, just name the scan ID or refer to the scan.

## Load into GitHub code scanning {#github}

Upload the SARIF file in a GitHub workflow with `github/codeql-action/upload-sarif`:

```yaml GitHub Actions
- uses: github/codeql-action/upload-sarif@v3
  with:
    sarif_file: con10er-0.7.1-scan-2026-12-19.sarif
    category: con10er-image-scan
```

Every finding becomes an alert with its severity. Without a known location in the image it points to the `Dockerfile`, because that is where the fix is made.

## Export through the API {#api}

`GET /api/v1/scans/{scanId}/export?format=md|json|csv|sarif` returns the same files. Optional: `lang=de|en`, `severity=high` (minimum severity), `fixable=true`, `q=…`. With an API token this works from CI too:

```bash Export through the API
curl -fsS -H "Authorization: Bearer $CON10ER_TOKEN" \
  "https://con10er.example.com/api/v1/scans/$SCAN_ID/export?format=json&fixable=true" \
  -o scan.json
```

## Typical fixes {#beheben}

1. **Update the base image:** most findings in operating system packages disappear when you rebuild the image (`docker build --pull`) or choose a newer base image, e.g. a newer Debian release.
2. **Raise dependencies:** for language packages raise the version in the project and commit the lock file: `go get module@version` and `go mod tidy`, `npm install package@version`, `pip install 'package>=version'`.
3. **Update the Go toolchain:** findings in the package `stdlib` concern the Go version a binary was built with. Set a patched `toolchain` in `go.mod` and use a matching build image (`golang:1.27.5-bookworm`), then rebuild.
4. **Third-party programs in the image:** if the finding comes from a bundled tool (column **Location**, e.g. `docker-compose`), only its newer release helps – or building it yourself from source with current dependencies.
5. **Scan again:** after the rebuild scan the image again; only then is the finding really gone. What cannot be fixed you document as an [exception](hb:schwachstellen/ausnahmen).
