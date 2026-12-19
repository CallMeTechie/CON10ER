---
title: SBOM & Lizenzen
summary: Stückliste aller Pakete in den Images eines Stacks, Export als SPDX 2.3 und CycloneDX 1.6, mit Hinweisen zu Lizenzen wie AGPL, SSPL oder RSAL.
order: 64
runtimes: [docker]
related: [schwachstellen/scanner-module, schwachstellen/export]
open_in: /scans?tab=sbom
open_in_label: Schwachstellen › SBOM & Lizenzen
keywords: [sbom, software bill of materials, stückliste, spdx, cyclonedx, lizenz, agpl, sspl, rsal, busl, lizenzprüfung]
updated: 0.9.0
questions: Wie bekomme ich eine SBOM meiner Images? | Welche Lizenzen stecken in meinem Stack? | Ist AGPL ein Problem?
---

**SBOM & Lizenzen** listet alle Pakete der Images eines Stacks (oder eines einzelnen Images) mit Version, Typ und Lizenz. Es ist ein [Scanner-Modul](hb:schwachstellen/scanner-module).

## Wie es entsteht {#wie}

Trivy (dieselbe gepinnte Version wie beim Image-Scan) liest das Image vom Host und liefert die Pakete als CycloneDX. CON10ER speichert Name, Version, Typ, purl und Lizenzen und schreibt daraus beide Exportformate selbst, damit sie dieselben Daten zeigen:

- **SPDX 2.3** (JSON)
- **CycloneDX 1.6** (JSON)

Außerdem gibt es die Liste als CSV, JSON und Markdown.

## Lizenzen {#lizenzen}

Die Übersicht fasst Lizenzen in Familien zusammen (MIT, GPL, Apache, BSD, LGPL, sonstige freie, ohne Angabe). Lizenzen, die einen Blick brauchen, stehen mit Hinweis daneben:

- **AGPL:** unverändert genutzt kein Handlungsbedarf; wer eine veränderte Fassung Dritten über das Netz anbietet, muss deren Quelltext bereitstellen.
- **SSPL, RSAL (Redis):** keine Open-Source-Lizenzen; für den Betrieb im eigenen Stack meist unkritisch, nicht als Dienst an Dritte weiterverkaufen.
- **BUSL, Elastic, Commons Clause, CC-BY-NC:** Nutzungsgrenzen des Herstellers lesen.

GPL in Betriebssystem-Paketen ist üblich und nur ein Hinweis. Die Hinweise sind **keine Rechtsberatung**.

## Grenzen {#grenzen}

- Erkannt werden Pakete, die Trivy kennt (Distributionen und Sprachpakete). Selbst kompilierte Programme ohne Paketangaben fehlen; eine Lizenz aus dem Label `org.opencontainers.image.licenses` nimmt CON10ER mit auf.
