---
title: Scanner-Module
summary: Neben dem Image-Scan gibt es vier zubuchbare Prüfungen – was sie kosten, wie Kontingente zählen und wer sie für wen freischaltet.
order: 60
runtimes: [docker]
related: [schwachstellen/secret-scan, schwachstellen/konfiguration, schwachstellen/host-check, schwachstellen/sbom, schwachstellen/richtlinien, lizenz/eintragen]
open_in: /settings/server/scan-modules
open_in_label: Einstellungen › Server › Scanner-Module
keywords: [scanner-module, module buchen, kontingent, scan-paket, pauschale, pro scan, abrechnung, preise mandant, überziehung, nicht geprüft, scan_secrets, scan_config, scan_host_cis, scan_sbom]
updated: 0.9.0
questions: Welche Scanner-Module gibt es? | Was passiert, wenn das Kontingent leer ist? | Wie gebe ich Module an Mandanten weiter? | Was kostet ein Scan des Assistenten?
---

Der **Schwachstellen-Scan der Images** (Grype oder Trivy) ist immer dabei. Vier Prüfungen kommen als **Scanner-Module** dazu:

| Modul | Prüft | Läuft |
|---|---|---|
| [Secret-Scan](hb:schwachstellen/secret-scan) | Passwörter, Tokens, private Schlüssel in compose.yaml, .env und Image-Ebenen | von Hand, nach Zeitplan, bei jedem Deploy (Stack-Dateien) |
| [Konfigurations-Prüfung](hb:schwachstellen/konfiguration) | riskante Einstellungen in Compose-Stacks | von Hand, nach Zeitplan, bei jedem Deploy |
| [Host-Check](hb:schwachstellen/host-check) | den Docker-Host nach dem CIS Docker Benchmark | von Hand, wöchentlich nach Zeitplan |
| [SBOM & Lizenzen](hb:schwachstellen/sbom) | Pakete und Lizenzen der Images | von Hand, nach Zeitplan |

**Kubernetes-Prüfung** und **Externer Scan** sind angekündigt („Bald“) und noch nicht gebaut.

## Lizenz und Kontingent {#lizenz}

Welche Module eine Installation hat, steht in ihrer Lizenz (ACTIV.8): je Modul ein Schalter (`scan_secrets`, `scan_config`, `scan_host_cis`, `scan_sbom`) und ein Kontingent (`…_quota`). Ein Kontingent von −1 heißt **Pauschale** (unbegrenzt), eine Zahl heißt **Scan-Pakete**: so viele Scans, 12 Monate gültig. Gekauft wird im CON10ER-Shop; die nächste Online-Prüfung der Lizenz schaltet das Modul frei, ein neuer Schlüssel ist nicht nötig.

CON10ER zählt jeden Scan selbst – die Scans aller Mandanten zusammen gegen das Kontingent der Installation. Bei **80 %** und **100 %** gibt es eine Benachrichtigung (`scan.module.quota`).

## Wenn das Kontingent leer ist {#leer}

- **Scans von Hand, nach Zeitplan und durch den Assistenten** starten nicht mehr.
- **Prüfungen beim Deploy** laufen bis **+10 %** weiter („Überziehung“, im Export markiert). Danach geht das Deploy **ohne diese Prüfung** weiter, mit dem Hinweis „nicht geprüft“ im Protokoll und einer Benachrichtigung (`scan.module.unchecked`).
- Der Betreiber kann unter [Einstellungen › Server › Scanner-Module](app:/settings/server/scan-modules) auch wählen, dass Deploys sofort ohne Prüfung weiterlaufen.
- Eine Scan-Richtlinie mit **„Ohne Prüfung nicht deployen“** blockiert stattdessen (siehe [Scan-Richtlinien](hb:schwachstellen/richtlinien#module)).

## Für Mandanten freischalten (Betreiber) {#betreiber}

Unter **Einstellungen › Server › Scanner-Module** legst du je Mandant und Modul fest, wie er es nutzen darf:

- **kostenlos** – der Mandant bucht, ohne zu zahlen,
- **Pauschale** – Preis pro Monat,
- **pro Scan** – Preis je Scan,
- **kein Zugriff** – der Mandant sieht das Modul nicht als Reiter, nur ausgegraut in den Einstellungen.

Weitergeben kannst du nur, was deine Lizenz enthält. Dein eigener Mandant nutzt alle Module der Lizenz ohne Buchung und kostenlos. Die **Vorlage für neue Mandanten** gibt neuen Mandanten Angebote, gebucht ist damit noch nichts.

Für deine Rechnungen exportierst du je Monat **Buchungen, Pauschalen und Einzel-Scans je Mandant** als CSV oder JSON. CON10ER zieht kein Geld ein. Eine Pauschale zählt im Monat voll, wenn das Modul in diesem Monat gebucht war.

## Buchen (Mandant) {#buchen}

Unter [Einstellungen › Mandant › Scanner](app:/settings/tenant/scanning) sieht ein Mandant die angebotenen Module mit Preis, Buchung und Verbrauch des Monats:

- **Buchen** gilt sofort, braucht das Recht `scan:book` (Mandanten-Admins) und eine Bestätigung des Preises; die Buchung steht im Audit-Log.
- **Kündigen** wirkt zum Monatsende; die Ergebnisse bleiben lesbar.
- Für Module **pro Scan** setzt du eine **Obergrenze** je Monat. Ist sie erreicht, laufen nur noch die Prüfungen beim Deploy (ohne weitere Kosten).

Vor jedem kostenpflichtigen Scan zeigt CON10ER den Preis.

## Der Assistent {#assistent}

Der Assistent startet gebuchte Module (`scan_secrets`, `scan_config`, `scan_host`, `scan_sbom`) wie jede andere Änderung als Plan; im Plan steht, was der Scan kostet. Jeder seiner Scans zählt wie ein eigener. Die **Nachprüfung gleich nach seiner Korrektur** desselben Stacks ist kostenlos. Ausnahmen und Fehlalarme legt der Assistent nie an – das entscheidet ein Mensch.

## Grenzen {#grenzen}

- ACTIV.8 kennt (noch) keine Rückmeldung des Verbrauchs: CON10ER zählt lokal und nimmt das Kontingent der Lizenz als Obergrenze für 12 Monate ab dem ersten Auftauchen des Kontingents.
- Weiterverkauf mit Aufschlag durch Provider ist noch nicht möglich; Preise legt der Betreiber fest.
