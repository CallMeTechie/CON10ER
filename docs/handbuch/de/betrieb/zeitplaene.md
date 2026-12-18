---
title: Jobs und Zeitpläne
summary: Wiederkehrende Aufgaben wie Backups, Scans, Updates und Aufräumen laufen als Jobs – sofort oder nach Zeitplan.
order: 70
related: [backups/richtlinien, schwachstellen/scans, schwachstellen/image-updates, container/images#aufraeumen]
open_in: /schedules
open_in_label: Zeitpläne
keywords: [zeitplan, cron, job, wiederkehrend, nachts, automatisch, jobs, warteschlange]
updated: 0.2.0
---

Länger laufende Arbeit erledigt CON10ER als **Job** im Hintergrund. Jobs überstehen einen Neustart des Servers und werden bei Fehlern wiederholt.

## Job-Typen {#typen}

| Typ | Was er tut |
|---|---|
| Backup | sichert eine Backup-Richtlinie |
| Schwachstellen-Scan | scannt ein Image oder alle Images eines Hosts |
| Image-Update-Prüfung | fragt Registries nach neueren Ständen |
| Stack-Auto-Update | deployt einen Stack mit frischen Images, wenn es Updates gibt |
| Git-Abgleich | gleicht einen Stack mit Git ab, auf Wunsch mit Deploy |
| Aufräumen | entfernt ungenutzte Images, Netzwerke und Volumes |
| Befehl im Container | führt einen Befehl in einem laufenden Container aus |

## Zeitplan anlegen {#anlegen}

1. Öffne **Zeitpläne** und lege einen Zeitplan an. [In CON10ER öffnen: Zeitpläne](app:/schedules)
2. Wähle Typ, Host und Ziel des Jobs.
3. Gib den Zeitpunkt als Cron-Ausdruck an, etwa `30 2 * * *` für täglich 02:30, oder als `@daily`.
4. Wähle die Zeitzone. CON10ER zeigt dir die nächsten Termine zur Kontrolle.

War der Server zum Termin aus, läuft der Zeitplan nach dem Start einmal nach.

## Jobs verfolgen {#jobs}

Unter **Zeitpläne & Jobs › Jobs** siehst du laufende und fertige Jobs mit Protokoll. Wartende Jobs lassen sich abbrechen. Fertige Jobs werden nach `CON10ER_JOB_RETENTION_DAYS` gelöscht.
