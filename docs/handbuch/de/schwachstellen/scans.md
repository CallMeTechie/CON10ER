---
title: Schwachstellen-Scans
summary: Images mit Grype oder Trivy auf bekannte Sicherheitslücken prüfen – einzeln, nach jedem Deploy oder per Zeitplan.
order: 10
runtimes: [docker]
related: [schwachstellen/richtlinien, schwachstellen/ausnahmen, schwachstellen/image-updates, betrieb/zeitplaene]
open_in: /scans
open_in_label: Schwachstellen
keywords: [scan, schwachstelle, cve, grype, trivy, sicherheitslücke, critical, high, befund, fix]
updated: 0.2.0
questions: Welche kritischen Lücken haben meine Images? | Wie oft sollte ich scannen?
---

Ein **Scan** vergleicht die Pakete in einem Image mit Datenbanken bekannter Sicherheitslücken (CVEs). Das Ergebnis sind **Befunde** mit Schweregrad und, falls vorhanden, der Version mit Fix.

## So läuft ein Scan {#ablauf}

Der Scanner (Grype oder Trivy) läuft als kurzlebiger Container auf dem Host, auf dem das Image liegt. Das Image wird nicht übertragen. Die Datenbank des Scanners liegt in einem Cache-Volume, damit nicht jeder Scan alles neu lädt.

## Scans starten {#starten}

- **Einzeln:** im Image oder Container auf **Scannen** klicken.
- **Nach jedem Deploy:** in den Scan-Einstellungen des Hosts „Nach Deploy scannen“ einschalten.
- **Regelmäßig:** mit einem Zeitplan vom Typ „Schwachstellen-Scan“, etwa nachts alle Images.

## Ergebnisse lesen {#ergebnisse}

Unter **Schwachstellen** siehst du die neuesten Ergebnisse je Image. Die Zahl in der Seitenleiste zählt kritische Lücken. Filter helfen: Mindestschwere, nur mit Fix, Suche nach CVE oder Paket.

> [!TIPP]
> Konzentriere dich auf **Critical und High mit Fix**. Die behebst du meist mit einem neueren Image-Tag, siehe [Image-Updates](hb:schwachstellen/image-updates).

## Gut zu wissen {#hinweise}

- Läuft der Agent mit `CON10ER_AGENT_DENY_PRIVILEGED=true`, scheitern Scans dort: Der Scanner braucht den Docker-Socket.
- Alte Ergebnisse werden nach `CON10ER_SCAN_RETENTION_DAYS` gelöscht, das neueste je Image bleibt.
