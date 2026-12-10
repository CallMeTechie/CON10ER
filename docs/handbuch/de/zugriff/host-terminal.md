---
title: Host-Terminal
summary: Eine abgesicherte Shell direkt auf einem Agent-Host – standardmäßig aus, nur mit Freischaltung, eigenem Recht und frischem zweiten Faktor.
order: 60
related: [hosts/agent, zugriff/zwei-faktor, zugriff/audit-log]
keywords: [host-terminal, host shell, ssh, nsenter, root, wartung]
updated: 0.2.0
---

Manchmal brauchst du eine Shell auf dem Server selbst. Das **Host-Terminal** öffnet sie im Browser, ohne SSH. Weil das so mächtig ist, ist es mehrfach abgesichert.

## Voraussetzungen {#voraussetzungen}

Alle vier müssen erfüllt sein:

1. Der Agent läuft mit `CON10ER_AGENT_HOST_SHELL=true`.
2. Ein Administrator schaltet das Host-Terminal für die Umgebung ein.
3. Du hast das Recht `host:shell` über eine Rollenbindung genau für diese Umgebung. Keine vordefinierte Rolle enthält es.
4. Du hast deinen zweiten Faktor in den letzten fünf Minuten bestätigt.

Die lokale Umgebung hat kein Host-Terminal.

## Sicher arbeiten {#sicherheit}

- Lege auf dem Host einen eigenen Wartungsbenutzer an und setze `CON10ER_AGENT_HOST_SHELL_USER`, statt als root zu arbeiten.
- Jede Sitzung wird immer aufgezeichnet und steht mit Beginn und Ende im Audit-Log.
- Sitzungen enden nach einer Höchstdauer und bei Inaktivität.
