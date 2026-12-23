---
title: Ergebnisse lesen, exportieren und beheben
summary: Die Ergebnisseite eines Scans erklärt, Export als Markdown, JSON, CSV oder SARIF, Übergabe an Entwickler und KI-Assistenten und die typischen Korrekturen.
order: 15
runtimes: [docker]
related: [schwachstellen/funktionsweise, schwachstellen/scans, schwachstellen/ausnahmen, assistent/ueberblick]
open_in: /scans
open_in_label: Schwachstellen
keywords: [export, exportieren, markdown, json, csv, sarif, github code scanning, für ki kopieren, ki, entwickler, bericht, beheben, go toolchain, basis-image, abhängigkeiten aktualisieren]
updated: 0.12.0
questions: Wie gebe ich Scan-Ergebnisse an Entwickler weiter? | Wie lade ich Befunde in GitHub Code Scanning? | Wie behebe ich die gemeldeten Lücken?
---

Ein Scan ist erst nützlich, wenn jemand die Befunde behebt. Die Ergebnisseite zeigt sie übersichtlich, der Export bringt sie zu den Entwicklern, in Tickets, in GitHub oder direkt zu einem KI-Assistenten.

## Die Ergebnisseite {#ergebnisseite}

Unter **Schwachstellen** öffnest du einen Scan. Oben stehen Image, Host, **Scanner mit Version** und Zeitpunkt, darunter:

- **Kacheln je Schweregrad** mit der Zahl der Befunde und wie viele davon behebbar sind.
- **Einordnung:** ist etwas zu tun, warum und was empfohlen wird, siehe [Einordnung](hb:schwachstellen/scans#einordnung). Sie steht auch im Export als Markdown und JSON.
- **Eckdaten:** Datenbank-Stand (bei Grype), Dauer, wer den Scan ausgelöst hat, Image-ID, Digest und das verwendete Scanner-Image. Der Digest zeigt eindeutig, welcher Stand des Images gescannt wurde.
- **Befunde** als Tabelle: Schweregrad, Kennung (verlinkt auf die Quelle), Paket mit Typ und **Ort im Image** (etwa `in /usr/local/bin/docker-compose`), installierte Version, **Behoben in** und Titel.

Mit den Filtern grenzt du ein: Mindestschwere, **Nur behebbare** und Suche nach Kennung, Paket oder Titel. Was die Spalten bedeuten, erklärt [So funktioniert ein Schwachstellen-Scan](hb:schwachstellen/funktionsweise#behebbar).

## Exportieren {#formate}

Rechts oben öffnet **Exportieren** die Formate. Die Datei heißt nach Image und Scan-Datum, zum Beispiel `con10er-0.7.1-scan-2026-12-19.md`:

| Format | Für wen | Inhalt |
|---|---|---|
| Markdown | Entwickler, Tickets, KI-Assistenten | Eckdaten, Zusammenfassung, „Was zu tun ist“ pro Paket mit Befehl, alle Befunde als Tabelle |
| JSON | Skripte und Werkzeuge | stabiles Schema `con10er.scan-export/v1` mit Scan, Befunden und Behebungsvorschlägen |
| CSV | Tabellenkalkulation | ein Befund pro Zeile mit Kopfzeile, UTF-8 |
| SARIF 2.1.0 | GitHub Code Scanning und andere Sicherheitswerkzeuge | ein Ergebnis pro Befund mit Schweregrad und Ort |

Sind Filter gesetzt, erscheint **Export: nur gefilterte**. Angehakt enthält der Export nur die gefilterten Befunde (die Zusammenfassung zählt weiter alle); sonst immer alle. Jeder Export steht im [Audit-Log](hb:zugriff/audit-log) (`scan.export`). Exportieren darf, wer den Scan sehen darf (`scan:read` für den Host).

## An Entwickler und KI übergeben {#ki}

**Für KI kopieren** legt den Markdown-Bericht in die Zwischenablage. Füge ihn in einen KI-Assistenten, ein Ticket oder einen Chat ein. Der Bericht ist dafür gebaut:

- Er nennt Image, Digest, Scanner und Datenbank-Stand, damit klar ist, *was* geprüft wurde.
- **Was zu tun ist** fasst Befunde nach Paket, Version und Ort zusammen, das Wichtigste zuerst, mit einem passenden Befehl, etwa `go get golang.org/x/net@v0.64.0 && go mod tidy` oder „Go-Toolchain auf ≥ 1.27.5“.
- Ein kurzer Hinweis bittet KI-Assistenten, konkrete Änderungen an Dockerfile und Abhängigkeiten vorzuschlagen und keine Versionsnummern zu erfinden.

Eine mögliche Bitte an den Assistenten: „Hier ist der Scan-Bericht unseres Images. Schlage die Änderungen an Dockerfile und go.mod vor, die alle behebbaren Befunde beseitigen.“

> [!TIPP]
> Der eingebaute KI-Assistent und angebundene MCP-Clients holen denselben Bericht mit dem Werkzeug `export_scan_report` – du musst nichts kopieren, nur die Scan-ID nennen oder auf den Scan verweisen.

## In GitHub Code Scanning laden {#github}

Die SARIF-Datei lädst du in einem GitHub-Workflow mit `github/codeql-action/upload-sarif` hoch:

```yaml GitHub Actions
- uses: github/codeql-action/upload-sarif@v3
  with:
    sarif_file: con10er-0.7.1-scan-2026-12-19.sarif
    category: con10er-image-scan
```

Jeder Befund wird ein Alert mit Schweregrad. Ohne bekannten Ort im Image zeigt er auf das `Dockerfile`, denn dort wird die Korrektur gemacht.

## Export per API {#api}

`GET /api/v1/scans/{scanId}/export?format=md|json|csv|sarif` liefert dieselben Dateien. Optional: `lang=de|en`, `severity=high` (Mindestschwere), `fixable=true`, `q=…`. Mit einem API-Token klappt das auch aus der CI:

```bash Export per API
curl -fsS -H "Authorization: Bearer $CON10ER_TOKEN" \
  "https://con10er.example.com/api/v1/scans/$SCAN_ID/export?format=json&fixable=true" \
  -o scan.json
```

## Typische Korrekturen {#beheben}

1. **Basis-Image aktualisieren:** Die meisten Befunde in Betriebssystem-Paketen verschwinden, wenn du das Image neu baust (`docker build --pull`) oder ein neueres Basis-Image wählst, etwa eine neuere Debian-Version.
2. **Abhängigkeiten anheben:** Für Sprachpakete die Version im Projekt erhöhen und das Lockfile committen: `go get modul@version` und `go mod tidy`, `npm install paket@version`, `pip install 'paket>=version'`.
3. **Go-Toolchain aktualisieren:** Befunde im Paket `stdlib` betreffen die Go-Version, mit der ein Binary gebaut wurde. Setze in `go.mod` eine gepatchte `toolchain` und nimm ein passendes Build-Image (`golang:1.27.5-bookworm`), dann neu bauen.
4. **Fremde Programme im Image:** Stammt der Befund aus einem mitgelieferten Werkzeug (Spalte **Ort**, z. B. `docker-compose`), hilft nur dessen neuere Version – oder es aus den Quellen mit aktuellen Abhängigkeiten selbst zu bauen.
5. **Neu scannen:** Nach dem Neubau das Image erneut scannen; erst dann ist der Befund wirklich weg. Was sich nicht beheben lässt, dokumentierst du als [Ausnahme](hb:schwachstellen/ausnahmen).
