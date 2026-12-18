---
title: Audit-Log
summary: Jede Aktion steht mit Person, Zeit und Ergebnis im Audit-Log. Eine Hash-Kette zeigt, ob jemand Einträge verändert hat.
order: 50
related: [zugriff/benutzer-und-rollen, container/logs-und-terminal, assistent/ueberblick]
open_in: /settings/tenant/audit
open_in_label: Audit-Log des Mandanten
keywords: [audit, audit-log, protokoll, nachvollziehen, hash-kette, integrität, wer hat, aufzeichnung]
updated: 0.2.0
---

Das **Audit-Log** beantwortet die Frage: Wer hat wann was getan? Jede Änderung, jede Anmeldung und jeder Zugriff des KI-Assistenten steht dort.

## Einträge lesen {#lesen}

Jeder Eintrag zeigt Zeit, Akteur, Aktion (etwa `stack.deploy`), Ziel und Ergebnis. Filter helfen nach Person, Aktion oder Zeitraum. Aktionen des Assistenten erkennst du am Akteur `assistant:<konto>`, automatische Aktionen an `system`.

## Integrität prüfen {#integritaet}

Die Einträge bilden eine Hash-Kette: Jeder Eintrag enthält einen Fingerabdruck des vorigen. Mit **Integrität prüfen** stellst du fest, ob jemand die Datenbank nachträglich verändert hat.

## Terminal-Aufzeichnungen {#aufzeichnungen}

Container- und Host-Terminals werden aufgezeichnet. Im Audit-Log spielst du sie wie ein Video ab.

Lesen darf, wer `audit:read` hat, etwa die Rollen Administrator und Auditor.
