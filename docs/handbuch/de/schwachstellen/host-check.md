---
title: Host-Check
summary: Prüft Docker-Hosts nach dem CIS Docker Benchmark 1.6 – mit über 100 Prüfungen, Ergebnis in Prozent und konkreten Korrekturen.
order: 63
runtimes: [docker]
related: [schwachstellen/scanner-module, hosts/agent, betrieb/haertung]
open_in: /scans?tab=host
open_in_label: Schwachstellen › Host
keywords: [host-check, cis, cis docker benchmark, daemon.json, no-new-privileges, live-restore, icc, userns-remap, audit-regeln, härtung host]
updated: 0.12.0
questions: Wie sicher ist mein Docker-Host eingestellt? | Was prüft der Host-Check? | Ändert CON10ER meine daemon.json?
---

Der **Host-Check** prüft einen Docker-Host nach den Empfehlungen des **CIS Docker Benchmark 1.6** (eigene Umsetzung von CON10ER). Er ist ein [Scanner-Modul](hb:schwachstellen/scanner-module).

## Wie er prüft {#wie}

- **Docker-API:** Einstellungen des Daemons (Live-Restore, Speichertreiber, Sicherheitsoptionen, Registries) und alle laufenden Container (privilegiert, Capabilities, Mounts, Ports, Limits, Namensräume …).
- **Kurzlebiger Prüf-Container:** Wie die Scanner startet CON10ER einen kleinen Container (`busybox`, gepinnt) mit dem Dateisystem des Hosts **nur lesbar** unter `/host` und dem Prozessraum des Hosts. Er liest Besitzer und Rechte der Docker-Dateien, `/etc/docker/daemon.json`, die Audit-Regeln, die Partitionen und die Befehlszeile von `dockerd` – und löscht sich danach.

Agenten mit `CON10ER_AGENT_DENY_PRIVILEGED=true` lassen den Prüf-Container nicht zu.

## Ergebnis {#ergebnis}

Jede Prüfung ist **bestanden**, **Warnung** (manuell prüfen), **fehlgeschlagen**, **Hinweis** oder **nicht zutreffend** (z. B. Swarm ohne Swarm). Das Ergebnis in Prozent ist der Anteil der bestandenen an bestandenen, gewarnten und fehlgeschlagenen Prüfungen. Die Prüfungen sind nach den sieben Bereichen des Benchmarks gruppiert; der Vergleich zur letzten Prüfung steht daneben.

Lege unter [Einstellungen › Mandant › Scanner](app:/settings/tenant/scanning?tab=schedule) einen **wöchentlichen** Zeitplan an; jeder Lauf zählt wie ein Check von Hand.

Über den Befunden steht die **Einordnung**: Kritische offene Punkte bedeuten „Jetzt handeln“, hohe „Bald beheben“, sonst „Nichts zu tun“. Ausnahmen zählen nicht mit. Mit KI-Zugang erklärt die KI das Ergebnis; sie bekommt nur Regel, allgemeinen Titel, Schweregrad und Anzahl, keine Namen von Hosts oder Containern. Mehr unter [Einordnung](hb:schwachstellen/scans#einordnung).

## Korrekturen {#korrektur}

Viele Befunde nennen die passende Zeile für `/etc/docker/daemon.json` (z. B. `"no-new-privileges": true`). Änderungen am Host macht ein Mensch: CON10ER ändert die daemon.json nicht selbst. **Als Plan an den Assistenten** lässt dir eine Anleitung schreiben. Ohne Live-Restore starten beim Neustart des Daemons alle Container neu – plane ein Wartungsfenster.

## Grenzen {#grenzen}

- Einige Empfehlungen lassen sich nicht automatisch prüfen (gehärteter Host, Herkunft der Images); sie erscheinen als Hinweis.
- Container von CON10ER selbst, die den Docker-Socket brauchen (Agent), zählen bei 5.31 nicht.
