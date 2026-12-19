---
title: Konfigurations-Prüfung
summary: Regeln für riskante Einstellungen in Compose-Stacks – privilegiert, Docker-Socket, offene Ports, root, Limits – und wie die Deploy-Richtlinie sie behandelt.
order: 62
runtimes: [docker]
related: [schwachstellen/scanner-module, schwachstellen/richtlinien, schwachstellen/ausnahmen, stacks/deploy-und-rollback]
open_in: /scans?tab=config
open_in_label: Schwachstellen › Konfiguration
keywords: [konfigurations-prüfung, compose prüfen, privileged, docker.sock, docker-socket, cap_add, root, speicherlimit, cpu-limit, port 0.0.0.0, latest, network_mode host, healthcheck, read_only]
updated: 0.9.0
questions: Welche Compose-Einstellungen sind riskant? | Warum blockiert mein Deploy wegen der Konfiguration? | Wie übernehme ich eine Korrektur?
---

Die **Konfigurations-Prüfung** liest die Compose-Datei so, wie Docker sie startet (`docker compose config`), und prüft jeden Dienst. Sie ist ein [Scanner-Modul](hb:schwachstellen/scanner-module) und läuft bei jedem Deploy, von Hand und nach Zeitplan.

## Regeln {#regeln}

| Regel | Schwere | Standard beim Deploy |
|---|---|---|
| Privilegierter Modus (`privileged`) | Kritisch | blockiert |
| Docker-Socket eingebunden | Kritisch | blockiert |
| Port auf allen Adressen offen (`0.0.0.0`, auch Host-Modus; 80 und 443 ausgenommen) | Hoch | blockiert |
| Host-Netzwerk, Host-PID oder Host-IPC | Hoch | blockiert |
| Zusätzliche Capabilities (`SYS_ADMIN`, `NET_ADMIN` …) | Hoch | warnt |
| Sicherheitsprofil abgeschaltet (seccomp, AppArmor) | Hoch | warnt |
| Läuft als root | Mittel | warnt |
| Keine Speicher-/CPU-Limits | Mittel | warnt |
| Image ohne feste Version (`latest`) | Mittel | warnt |
| Kein Healthcheck | Niedrig | warnt |
| Schreibbares Root-Dateisystem | Info | nur anzeigen |
| Secret im Klartext in der Umgebung | Hoch | nur anzeigen (das erledigt der Secret-Scan) |

Die Aktionen je Regel stellst du in der [Scan-Richtlinie](hb:schwachstellen/richtlinien#module) ein.

## Ein Befund {#befund}

Jeder Befund nennt Stack, Dienst und Zeile in compose.yaml, erklärt das Risiko und zeigt eine Korrektur als Zeilen-Diff. **Änderung übernehmen** schreibt eine einzeilige Korrektur (z. B. `"127.0.0.1:3000:3000"`) in den Entwurf des Stacks; deployen machst du danach. **Assistent beheben lassen** übergibt den Befund an den Assistenten, der daraus einen Plan macht.

Eine **Ausnahme** gilt für eine Regel in einem Stack (optional nur für einen Dienst) – mit Begründung und Ablaufdatum, siehe [Ausnahmen](hb:schwachstellen/ausnahmen#module).

## Grenzen {#grenzen}

- „Läuft als root“ und „Kein Healthcheck“ berücksichtigen das Image nur, wenn es auf dem Host liegt.
- Die Prüfung sieht die Compose-Datei, nicht, was ein Container zur Laufzeit tut.
