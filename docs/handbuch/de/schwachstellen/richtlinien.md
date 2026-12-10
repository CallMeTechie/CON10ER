---
title: Scan-Richtlinien
summary: Bestimme pro Stack, Label oder als Standard, ob Deploys mit kritischen Lücken nur angezeigt, gewarnt oder blockiert werden.
order: 20
runtimes: [docker]
related: [schwachstellen/ausnahmen, schwachstellen/scans, hosts/labels, stacks/deploy-und-rollback]
open_in: /scans?tab=policies
open_in_label: Schwachstellen › Richtlinien
keywords: [scan-richtlinie, richtlinie, blockieren, warnen, deploy blockieren, policy, override, übergehen, critical mit fix]
updated: 0.2.0
questions: Wie verhindere ich Deploys mit kritischen Lücken? | Wer darf eine Blockade übergehen?
---

Eine **Scan-Richtlinie** entscheidet beim Deploy, was mit Lücken passiert. Sie gilt für die Oberfläche, die API, den KI-Assistenten, Git-Webhooks und Auto-Deploy gleichermaßen.

## Aktionen {#aktionen}

Für jede Klasse von Befunden wählst du eine Aktion:

- **Nur anzeigen:** Der Deploy läuft, die Befunde stehen im Dialog.
- **Warnen:** Der Deploy läuft, aber mit deutlicher Warnung im Dialog und im Protokoll.
- **Blockieren:** Der Deploy wird abgelehnt.

Die Klassen sind **Critical mit Fix**, **Critical ohne Fix** und **High mit Fix** ab einer Anzahl von Befunden, die du festlegst.

## Geltungsbereich {#geltung}

Eine Richtlinie gilt für einen **Stack**, für Hosts mit einem **Label** (etwa `env=prod`) oder als **Standard** für alle übrigen. Die genaueste gilt: Stack vor Label vor Standard.

[In CON10ER öffnen: Schwachstellen › Richtlinien](app:/scans?tab=policies)

## Beim Deploy {#beim-deploy}

Im Dialog **Prüfen & deployen** zeigt CON10ER, ob alle Images ein aktuelles Scan-Ergebnis haben und ob die Richtlinie erfüllt ist. Ist das letzte Ergebnis älter als die eingestellte Zeit, scannt CON10ER vorher neu.

Gibt es einen neueren Tag oder Stand eines Images, schlägt CON10ER ihn vor: **Tag übernehmen** oder **Beim Deploy laden**.

## Blockade übergehen {#uebergehen}

Wer das Recht `scan:override` hat, kann eine Blockade mit **Begründung** übergehen, etwa für einen dringenden Hotfix. Die Begründung steht im Audit-Log. Für einzelne bekannte Befunde ist eine [Ausnahme](hb:schwachstellen/ausnahmen) der bessere Weg.
