---
title: Monitoring im Überblick
summary: CON10ER zeichnet CPU, RAM, Disk, Netz und Neustarts jedes Hosts und Containers auf – in der eigenen Datenbank, ohne zusätzlichen Dienst – und zeigt den Verlauf bis zu einem Jahr zurück.
order: 10
related: [monitoring/uptime, monitoring/alarmregeln, monitoring/prometheus]
open_in: /monitoring
open_in_label: Monitoring
keywords: [monitoring, verlauf, cpu, ram, speicher, disk, netz, neustarts, oom, auslastung, langsam, top-verbraucher, ranking]
updated: 0.4.0
---

Unter **Monitoring** siehst du, wie stark deine Hosts und Container über die Zeit ausgelastet waren. CON10ER misst jeden erreichbaren Host einmal pro Minute: über den Agenten, über die Docker-API und für den eigenen Server direkt. Du brauchst dafür keinen Prometheus und keinen weiteren Container.

## Verlauf eines Hosts {#verlauf}

Der Reiter **Hosts** zeigt für den gewählten Host vier Diagramme:

- **CPU:** Auslastung des Hosts in Prozent, mit Durchschnitt und Spitze samt Uhrzeit.
- **RAM:** belegter Speicher im Verhältnis zum gesamten Speicher.
- **Disk:** Belegung des Dateisystems, das der Agent misst, und der Trend pro Tag.
- **Netz:** ein- und ausgehender Verkehr in Mbit/s.

Oben rechts wählst du den Zeitraum: **1 h**, **24 h**, **30 Tage** oder **1 Jahr**. Gilt für den Host eine Alarmregel, zeigt das Diagramm ihre Schwelle als gestrichelte Linie.

Darunter steht das **Container-Ranking**: alle Container des Hosts, sortiert nach ihrer durchschnittlichen CPU im Zeitraum, mit RAM, Netz und Neustarts. Damit beantwortest du die Frage „Warum ist der Host langsam?“ meist auf einen Blick.

## Verlauf eines Containers {#container}

In der Detailansicht eines Containers zeigt der Reiter **Verlauf** CPU, RAM, Netz und die Neustarts des Containers über 1 Stunde bis 1 Jahr. Ein gesetztes Speicherlimit erscheint als gestrichelte Linie. Unter **Ereignisse** stehen Neustarts mit ihrem Grund – zum Beispiel, wenn der Kernel den Container wegen Speichermangel beendet hat (OOM) – und Alarme, die für den Container ausgelöst wurden.

CON10ER erkennt einen Neustart an den Ereignissen der Container-Engine. Wird ein Container bei einem Deploy neu erzeugt, zählt das nicht als Neustart. Der Verlauf hängt am Namen des Containers und bleibt deshalb über Deploys hinweg erhalten.

## Speicherung und Platzbedarf {#speicher}

Der Verlauf liegt in der CON10ER-Datenbank (SQLite oder PostgreSQL) und wird nach Alter verdichtet:

| Auflösung | Aufbewahrt |
|---|---|
| 1 Minute | 48 Stunden |
| 15 Minuten | 30 Tage |
| 1 Stunde | 1 Jahr |

Das Verdichten und Aufräumen erledigt einmal pro Stunde der Job **monitoring_rollup** (Liste unter **Zeitpläne & Jobs › Jobs**). Pro Host und pro Container liegen so höchstens rund 14.500 Werte gleichzeitig in der Datenbank, jeder als kompakte Zeile aus ganzen Zahlen. Gemessen braucht ein Host mit 20 Containern im eingeschwungenen Zustand (ein Jahr Verlauf) **etwa 18 MB mit SQLite** und **etwa 75 MB mit PostgreSQL**, also rund 0,9 MB bzw. 3,5 MB pro Host oder Container. Mehr wird es nicht, weil Älteres gelöscht wird. Neustarts und andere Ereignisse bleiben ein Jahr.

## Mandanten {#mandanten}

Der Verlauf gehört zum Mandanten seines Hosts. Wechselt ein Host den Mandanten, sieht der neue Mandant auch den bisherigen Verlauf. Uptime-Checks, Alarmregeln, Vorfälle und Statusseiten legt jeder Mandant für sich an.

## Rechte {#rechte}

- Den Verlauf eines Hosts sieht, wer `environment:read` für den Host hat; Container und das Ranking brauchen zusätzlich `container:read`.
- Uptime-Checks, Alarmregeln, Vorfälle und Statusseiten sehen braucht `monitoring:read`.
- Anlegen, Ändern, Löschen und Vorfälle bestätigen braucht `monitoring:manage`.
- Den Prometheus-Export schaltet ein Plattform-Admin ein (`settings:manage`).

## Assistent {#assistent}

Der KI-Assistent kennt das Werkzeug **monitoring_query**: Frag ihn „Warum ist der Host kw-app-01 langsam?“, dann liest er Verlauf und Top-Verbraucher und nennt dir die Ursache. Uptime-Checks und Alarmregeln legt er über **uptime_*** und **alert_rule_*** als Plan an, den du freigibst. Alles steht auch über MCP und die REST-API zur Verfügung.

## Fehlersuche {#fehlersuche}

- **Keine Werte:** CON10ER misst nur Hosts, die erreichbar sind. Ein Agent muss verbunden sein, eine Docker-TCP-Verbindung erreichbar. Die ersten Werte erscheinen nach ein bis zwei Minuten.
- **Kein Netz beim Host:** Ältere Agenten (vor 0.4.0) melden den Netzverkehr des Hosts nicht. Aktualisiere den Agenten.
- **Disk passt nicht:** Gemessen wird das Dateisystem, auf dem der Agent seinen Pfad hat (`CON10ER_DISK_PATH`, Standard `/`); beim Server sein Datenverzeichnis.
