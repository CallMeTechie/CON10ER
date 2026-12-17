---
title: Alarmregeln
summary: Alarmregeln melden sich über deine Benachrichtigungskanäle, wenn ein Wert zu lange über oder unter einer Schwelle liegt – mit Auflösungsmeldung, Ruhezeiten und Eskalation.
order: 30
related: [monitoring/uptime, betrieb/benachrichtigungen, lizenz/editionen]
open_in: /monitoring/alerts
open_in_label: Monitoring › Alarmregeln
keywords: [alarm, alarmregel, schwelle, eskalation, ruhezeit, bereitschaft, benachrichtigung, sms, push, e-mail, bestätigen, testalarm]
updated: 0.4.0
---

Eine **Alarmregel** beobachtet eine Metrik von Hosts oder Containern oder das Ergebnis von Uptime-Checks. Liegt der Wert länger als die eingestellte **Dauer** über (oder unter) der **Schwelle**, löst die Regel aus und meldet sich über die [Benachrichtigungskanäle](hb:betrieb/benachrichtigungen) deines Mandanten. Ist alles wieder normal, kommt eine **Behoben**-Meldung an dieselben Kanäle.

## Bedingung {#bedingung}

| Metrik | Wert |
|---|---|
| CPU-, RAM-, Disk-Auslastung (Host) | Prozent |
| Disk voll in (Host) | Tage bis zur vollen Platte, aus dem Trend der letzten 24 h |
| Netz (Host) | Mbit/s ein und aus |
| CPU (Container) | Prozent einer CPU |
| RAM vom Limit (Container) | Prozent des Speicherlimits (nur mit Limit) |
| Neustarts (Container) | Neustarts in der letzten Stunde |
| Uptime: nicht erreichbar | alle Prüfpunkte schlagen fehl |
| Uptime: Antwortzeit | Millisekunden |
| TLS-Ablauf | Tage bis zum Ablauf |

Die **Dauer** verhindert Alarme bei kurzen Spitzen: Bei „CPU > 85 % für 5 min“ löst die Regel erst aus, wenn die CPU fünf Minuten lang über 85 % lag. **Gilt für** schränkt die Regel auf bestimmte Hosts, Stacks oder Checks ein; leer bedeutet alle des Mandanten.

## Eskalation {#eskalation}

Die erste Stufe geht sofort an einen Kanal. Weitere Stufen folgen nach einer Zeit, wenn der Alarm noch läuft, zum Beispiel:

1. sofort: E-Mail an die Technik,
2. nach 15 min: Push an die Bereitschaft,
3. nach 30 min: SMS-Kanal „Bereitschaft“.

Sobald jemand den Vorfall **bestätigt**, entfallen die weiteren Stufen.

## Ruhezeiten {#ruhezeiten}

In den Ruhezeiten (z. B. Mo–Fr 22:00–06:00 und am Wochenende) sammelt CON10ER Alarme nur. Läuft ein Alarm am Ende der Ruhezeit noch, wird er dann gemeldet; Alarme, die in der Ruhezeit kamen und gingen, fasst eine Meldung zusammen. Mit **Ausfälle trotzdem melden** gehen Alarme von Uptime-Checks auch nachts sofort raus. Die Zeiten gelten in der Zeitzone des CON10ER-Servers.

## Community und Pro {#pro}

Einfache Alarmregeln mit einer Stufe gibt es in jeder Edition. **Eskalation** (mehr als eine Stufe) und **Ruhezeiten** sind Pro-Funktionen (Lizenzwert `monitoring_alerts`). Läuft die Lizenz aus, bleiben deine Regeln erhalten und melden weiter über die erste Stufe – nur Ruhezeiten und weitere Stufen ruhen.

## Testalarm {#test}

**Testalarm senden** schickt eine Testmeldung an alle Kanäle der Eskalation. So prüfst du, ob E-Mail, Push oder Chat ankommen, ohne auf einen echten Ausfall zu warten. Unten im Formular siehst du, wie oft die Regel in den letzten 30 Tagen ausgelöst hat.
