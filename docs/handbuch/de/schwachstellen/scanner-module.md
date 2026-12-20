---
title: Scanner-Module
summary: Neben dem Image-Scan gibt es sechs zubuchbare Prüfungen – was sie kosten, wie Kontingente zählen und wer sie für wen freischaltet.
order: 60
runtimes: [docker, podman, swarm, kubernetes]
related: [schwachstellen/secret-scan, schwachstellen/konfiguration, schwachstellen/host-check, schwachstellen/sbom, schwachstellen/kubernetes-pruefung, schwachstellen/externer-scan, schwachstellen/richtlinien, lizenz/eintragen]
open_in: /settings/server/scan-modules
open_in_label: Einstellungen › Server › Scanner-Module
keywords: [scanner-module, module buchen, kontingent, scan-paket, pauschale, pro scan, abrechnung, preise mandant, überziehung, nicht geprüft, scan_secrets, scan_config, scan_host_cis, scan_sbom, scan_k8s, scan_external, add-on, add-on-schlüssel, cnss, cnsc, cnsh, cnsb, cnsk, cnse]
updated: 0.10.0
questions: Welche Scanner-Module gibt es? | Was passiert, wenn das Kontingent leer ist? | Wie gebe ich Module an Mandanten weiter? | Wo trage ich einen Add-on-Schlüssel ein? | Was kostet ein Scan des Assistenten?
---

Der **Schwachstellen-Scan der Images** (Grype oder Trivy) ist immer dabei. Sechs Prüfungen kommen als **Scanner-Module** dazu:

| Modul | Prüft | Läuft |
|---|---|---|
| [Secret-Scan](hb:schwachstellen/secret-scan) | Passwörter, Tokens, private Schlüssel in compose.yaml, .env und Image-Ebenen | von Hand, nach Zeitplan, bei jedem Deploy (Stack-Dateien) |
| [Konfigurations-Prüfung](hb:schwachstellen/konfiguration) | riskante Einstellungen in Compose-Stacks | von Hand, nach Zeitplan, bei jedem Deploy |
| [Host-Check](hb:schwachstellen/host-check) | den Docker-Host nach dem CIS Docker Benchmark | von Hand, wöchentlich nach Zeitplan |
| [SBOM & Lizenzen](hb:schwachstellen/sbom) | Pakete und Lizenzen der Images | von Hand, nach Zeitplan |
| [Kubernetes-Prüfung](hb:schwachstellen/kubernetes-pruefung) | RBAC, Pod-Sicherheit, NetworkPolicies, Limits, Images und Secrets eines Clusters (nur lesend) | von Hand, nach Zeitplan, nach jedem Manifest |
| [Externer Scan](hb:schwachstellen/externer-scan) | TLS, Zertifikat, offene Ports und Sicherheits-Header deiner Domains von außen, Note A+ bis F | von Hand, wöchentlich je Domain |

Gezählt wird je Prüfung: ein Stack, ein Image oder ein Host beim Secret-Scan, der Konfigurations-Prüfung, dem Host-Check und der SBOM, **ein Cluster** bei der Kubernetes-Prüfung und **eine Domain** beim Externen Scan.

## Lizenz und Kontingent {#lizenz}

Ein Modul ist frei, wenn es auf einem von zwei Wegen in der Lizenz steckt:

- **In der CON10ER-Lizenz selbst:** je Modul ein Schalter (`scan_secrets`, `scan_config`, `scan_host_cis`, `scan_sbom`, `scan_k8s`, `scan_external`) und ein Kontingent (`…_quota`). So ist es nur in internen Plänen; die Pläne des Shops enthalten keine Module.
- **Als Add-on mit eigenem Schlüssel:** Jedes Modul gibt es im CON10ER-Shop einzeln – als **Paket** (100 Scans, beim Host-Check 50 Scans, bei der Kubernetes-Prüfung 25 Prüfungen, beim Externen Scan 50 Domain-Prüfungen, 12 Monate), als **Pauschale** (unbegrenzt, jährlich) oder als kostenlose **Freigabe** des Herstellers. SBOM & Lizenzen gibt es nur als Pauschale. Der Schlüssel beginnt mit `CNSS` (Secret-Scan), `CNSC` (Konfigurations-Prüfung), `CNSH` (Host-Check), `CNSB` (SBOM & Lizenzen), `CNSK` (Kubernetes-Prüfung) oder `CNSE` (Externer Scan).

Ein Kontingent von −1 heißt **Pauschale** (unbegrenzt), eine Zahl heißt **Scan-Pakete**: so viele Scans, 12 Monate gültig. Mehrere Pakete desselben Moduls zählen zusammen, ebenso ein Paket zusätzlich zum Kontingent der Lizenz.

### Add-on-Schlüssel eintragen {#add-on}

Unter [Einstellungen › Server › Scanner-Module](app:/settings/server/scan-modules) trägst du im Kasten **Add-on-Lizenzen** den Schlüssel ein und klickst **Hinzufügen** (Rechte `tenant:manage` und `settings:manage`, nur im Betreiber-Mandanten). CON10ER schickt die Add-on-Schlüssel bei jeder Online-Prüfung zusammen mit dem Lizenzschlüssel von CON10ER an ACTIV.8 und nimmt das Modul nur aus dem **signierten Token** des Add-ons, das es mit den öffentlichen Schlüsseln von ACTIV.8 prüft. Gespeichert wird ein Schlüssel nur, wenn ACTIV.8 ihn für diese Installation bestätigt; sonst nennt CON10ER den Grund (unbekannt, abgelaufen, gesperrt, schon auf einer anderen Installation aktiv, im Plan schon enthalten).

- Add-ons brauchen einen **online geprüften Lizenzschlüssel** von CON10ER. Mit einer Offline-Lizenzdatei lassen sie sich nicht prüfen.
- Die Tabelle zeigt je Add-on Herkunft („Eigener Schlüssel“, „In der Lizenz enthalten“, „Mit der Lifetime-Lizenz“), Status, Kontingent und Laufzeit. Die Karten oben tragen den Hinweis **Add-on**, wenn ein Modul (auch) aus einem Add-on kommt.
- Ist ACTIV.8 nicht erreichbar, gilt ein Add-on wie die Lizenz bis zum Ablauf seines Tokens weiter und danach 14 Tage Kulanz. Ist die Lizenz von CON10ER ungültig oder abgelaufen, sind auch die Add-ons aus.
- **Entfernen** gibt den Schlüssel bei ACTIV.8 für diese Installation frei und löscht ihn (Audit `license.addon.remove`). Wer die Lizenz von CON10ER entfernt, gibt auch alle Add-on-Schlüssel frei.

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

Weitergeben kannst du nur, was deine Lizenz oder ein Add-on enthält. Dein eigener Mandant nutzt alle Module der Lizenz ohne Buchung und kostenlos. Die **Vorlage für neue Mandanten** gibt neuen Mandanten Angebote, gebucht ist damit noch nichts.

Für deine Rechnungen exportierst du je Monat **Buchungen, Pauschalen und Einzel-Scans je Mandant** als CSV oder JSON. CON10ER zieht kein Geld ein. Eine Pauschale zählt im Monat voll, wenn das Modul in diesem Monat gebucht war.

## Buchen (Mandant) {#buchen}

Unter [Einstellungen › Mandant › Scanner](app:/settings/tenant/scanning) sieht ein Mandant die angebotenen Module mit Preis, Buchung und Verbrauch des Monats:

- **Buchen** gilt sofort, braucht das Recht `scan:book` (Mandanten-Admins) und eine Bestätigung des Preises; die Buchung steht im Audit-Log.
- **Kündigen** wirkt zum Monatsende; die Ergebnisse bleiben lesbar.
- Für Module **pro Scan** setzt du eine **Obergrenze** je Monat. Ist sie erreicht, laufen nur noch die Prüfungen beim Deploy (ohne weitere Kosten).

Vor jedem kostenpflichtigen Scan zeigt CON10ER den Preis.

## Der Assistent {#assistent}

Der Assistent startet gebuchte Module (`scan_secrets`, `scan_config`, `scan_host`, `scan_sbom`, `scan_k8s`, `scan_external`) wie jede andere Änderung als Plan; im Plan steht, was der Scan kostet. Jeder seiner Scans zählt wie ein eigener. Die **Nachprüfung gleich nach seiner Korrektur** desselben Stacks ist kostenlos. Ausnahmen und Fehlalarme legt der Assistent nie an – das entscheidet ein Mensch.

## Grenzen {#grenzen}

- ACTIV.8 kennt (noch) keine Rückmeldung des Verbrauchs: CON10ER zählt lokal und nimmt das Kontingent der Lizenz als Obergrenze für 12 Monate ab dem ersten Auftauchen des Kontingents.
- Weiterverkauf mit Aufschlag durch Provider ist noch nicht möglich; Preise legt der Betreiber fest.
