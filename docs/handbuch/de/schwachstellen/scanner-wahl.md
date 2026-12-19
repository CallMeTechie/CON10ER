---
title: Grype oder Trivy
summary: Die beiden Scanner im Vergleich, wann du welchen nimmst und wo du ihn für Server, Mandant, Host oder einen einzelnen Scan einstellst.
order: 12
runtimes: [docker]
related: [schwachstellen/funktionsweise, schwachstellen/scans, mandanten/ueberblick, zugriff/audit-log]
open_in: /settings/server/scan-modules?tab=scanner
open_in_label: Einstellungen › Server › Scanner-Module › Scanner-Auswahl
keywords: [grype, trivy, scanner wählen, standard-scanner, con10er_scanner, scanner mandant, scanner host, vergleich, anchore, aqua security]
updated: 0.7.2
questions: Soll ich Grype oder Trivy verwenden? | Wo stelle ich den Scanner ein? | Darf ein Mandant einen anderen Scanner wählen?
---

CON10ER bringt zwei bewährte Open-Source-Scanner mit: **Grype** von Anchore und **Trivy** von Aqua Security. Beide arbeiten nach demselben Prinzip (siehe [So funktioniert ein Schwachstellen-Scan](hb:schwachstellen/funktionsweise)), unterscheiden sich aber in Datenbank und Details.

## Vergleich {#vergleich}

| | Grype | Trivy |
|---|---|---|
| Hersteller | Anchore | Aqua Security |
| Image in CON10ER | `anchore/grype:v0.122.1` | `aquasec/trivy:0.77.0` |
| Datenbank | Grype DB (NVD, GitHub, OSV, Distributionen) | Trivy DB (NVD, GitHub, OSV, Distributionen) |
| Datenbank-Stand im Ergebnis | ja (Build-Zeit und Schema) | nein |
| Kennungen | bevorzugt die Quelle (z. B. `GO-2026-7051`, `GHSA-…`) | bevorzugt CVE-Nummern (`CVE-…`) |
| Distributions-Hinweise ohne CVE | selten | ja, z. B. Debian-LTS-Meldungen (`DLA-…`) mit Schweregrad „Unbekannt“ |
| Aktualisierung | prüft bei jedem Scan | prüft, wenn die Datenbank veraltet ist |

Beide erkennen Betriebssystem-Pakete (Debian, Ubuntu, Alpine, Red Hat …) und Sprachpakete (Go, npm, Python, Java, Ruby, Rust, .NET, PHP).

## Welchen nehmen? {#empfehlung}

- **Grype** ist der Standard: schlank, schnell, mit klaren Go- und GitHub-Kennungen und dem Datenbank-Stand im Ergebnis. Für die meisten Installationen die richtige Wahl.
- **Trivy** lohnt sich, wenn ihr Trivy schon in der CI nutzt (gleiche Ergebnisse an beiden Stellen), wenn ihr Hinweise der Distributionen sehen wollt, die noch keine CVE haben, oder wenn eine Richtlinie ausdrücklich Trivy verlangt.
- **Zweite Meinung:** Bei einem wichtigen Image kannst du einmal mit dem anderen Scanner nachscannen. Unterschiede sind normal; was beide melden, ist sicher relevant.

## Wo du den Scanner einstellst {#einstellen}

- **Server (Betreiber):** [Einstellungen › Server › Scanner-Module › Scanner-Auswahl](app:/settings/server/scan-modules?tab=scanner) legt den Standard-Scanner für alle fest. Ohne Auswahl gilt die Umgebungsvariable `CON10ER_SCANNER` (Standard `grype`). Hier erlaubst du auch, dass Mandanten selbst wählen.
- **Mandant:** Ist es erlaubt, wählt ein Mandanten-Admin unter [Einstellungen › Mandant › Scanner › Scanner-Auswahl](app:/settings/tenant/scanning?tab=scanner) einen eigenen Scanner für die Hosts des Mandanten. Ändern darf, wer `scan:run` für den ganzen Mandanten hat.
- **Host:** Unter **Hosts › Bearbeiten** kann ein Admin für einen einzelnen Host einen Scanner festlegen.
- **Einzelner Scan:** Ein Klick auf **Scannen** bei einem Image öffnet einen kleinen Dialog; „Standard“ übernimmt die Einstellung, du kannst aber für diesen einen Scan Grype oder Trivy wählen. Auch Zeitpläne und die API (`scanner` im Auftrag) können ihn angeben.

## Welche Einstellung gilt? {#reihenfolge}

Die genaueste Angabe gewinnt:

1. die Auswahl beim Scan (Dialog, Zeitplan, API),
2. der Scanner des Hosts,
3. der Scanner des Mandanten – nur, solange der Betreiber das erlaubt,
4. der Standard des Servers,
5. `CON10ER_SCANNER`, sonst Grype.

Nimmt der Betreiber die Erlaubnis zurück, bleibt die Wahl des Mandanten gespeichert, gilt aber nicht mehr. Jede Änderung steht im [Audit-Log](hb:zugriff/audit-log). Welcher Scanner tatsächlich lief, zeigt die Ergebnisseite jedes Scans.

> [!HINWEIS]
> Wechselst du den Scanner, lädt der erste Scan auf jedem Host dessen Datenbank neu (siehe [Was auf dem Host passiert](hb:schwachstellen/funktionsweise#auf-dem-host)). Scan-Richtlinien und Ausnahmen gelten für beide Scanner gleich; achte aber darauf, dass Trivy dieselbe Lücke oft unter ihrer CVE-Nummer meldet, Grype unter der Kennung der Quelle.
