---
title: Uptime-Checks
summary: Uptime-Checks fragen Domains und Adressen regelmäßig ab – HTTP mit Statuscode, TCP-Verbindung und Ablauf des TLS-Zertifikats –, optional zusätzlich von einem zweiten Host.
order: 20
related: [monitoring/alarmregeln, monitoring/statusseiten, domains/routen]
open_in: /monitoring/uptime
open_in_label: Monitoring › Uptime
keywords: [uptime, check, erreichbarkeit, verfügbarkeit, http, tcp, tls, zertifikat, ablauf, ping, antwortzeit, vorfall, prüfpunkt]
updated: 0.4.0
---

Ein **Uptime-Check** prüft in einem festen Abstand (Standard: alle 60 Sekunden), ob ein Dienst antwortet. CON10ER speichert Antwortzeit und Ergebnis, berechnet die Verfügbarkeit über 30 Tage und legt bei einer Störung einen **Vorfall** an.

## Arten {#arten}

- **HTTP:** ruft eine Adresse mit `http://` oder `https://` auf. Erfolgreich ist ein Status zwischen 200 und 399; unter **Erwarteter Status** kannst du andere Werte angeben, z. B. `200` oder `200-299,401`. Optional muss die Antwort einen bestimmten Text enthalten.
- **TCP:** baut eine Verbindung zu `host:port` auf, z. B. `mail.example.de:993`.
- **TLS-Ablauf:** liest das Zertifikat von `host:port` (Standard 443) und meldet **bald ablaufend**, wenn es in weniger Tagen abläuft als eingestellt (Standard 14).

Liegt die Antwortzeit über der Grenze **Langsam ab** (Standard 1000 ms), steht der Check auf **langsam**.

## Ziele {#ziele}

Unter **Check hinzufügen** schlägt CON10ER die Domains deiner Routen vor: einen HTTP-Check und – bei HTTPS – einen TLS-Check pro Domain. Du kannst aber jede öffentliche Adresse prüfen, auch den Router im Büro.

## Zweiter Prüfpunkt {#zweiter-pruefpunkt}

Optional prüft zusätzlich der Agent eines zweiten Hosts, zum Beispiel ein Server im Keller des Büros. So erkennst du, ob ein Dienst wirklich ausgefallen ist oder nur CON10ER selbst nicht ins Netz kommt:

- **nicht erreichbar:** alle Prüfpunkte schlagen fehl.
- **teilweise gestört:** nur ein Prüfpunkt erreicht das Ziel nicht.

Der zweite Prüfpunkt braucht einen Agenten ab Version 0.4.0.

## Schutz interner Adressen {#schutz}

Checks dürfen keine internen Adressen abfragen: private Netze (z. B. `10.0.0.0/8`, `192.168.0.0/16`), Loopback (`127.0.0.1`, `localhost`) und die Metadaten-Adressen der Cloud-Anbieter (`169.254.169.254`). CON10ER weist solche Ziele beim Anlegen ab und prüft bei jedem Lauf erneut, wohin ein Name tatsächlich zeigt – auch auf dem zweiten Prüfpunkt.

Musst du einen Dienst im eigenen Netz prüfen, kann ein **Plattform-Admin** das für genau diesen Check erlauben (**Interne Adressen erlauben**). Ändert jemand anderes danach das Ziel, entfällt die Erlaubnis wieder.

## Vorfälle {#vorfaelle}

Wechselt ein Check auf **nicht erreichbar**, **teilweise gestört**, **langsam** oder **bald ablaufend**, legt CON10ER einen Vorfall an; ist alles wieder in Ordnung, endet er. Unter **Vorfälle** siehst du laufende und beendete Vorfälle. **Bestätigen** zeigt, dass sich jemand kümmert: Die nächste Eskalationsstufe einer Alarmregel entfällt dann.

Benachrichtigungen verschickt ein Check nicht selbst – dafür gibt es [Alarmregeln](hb:monitoring/alarmregeln), z. B. „Uptime: nicht erreichbar“.

## Fehlersuche {#fehlersuche}

- **„interne Adresse“:** Das Ziel liegt in einem gesperrten Netz oder der Name zeigt dorthin. Siehe [Schutz interner Adressen](hb:monitoring/uptime#schutz).
- **„Prüfpunkt nicht verfügbar“:** Der Agent des zweiten Hosts ist nicht verbunden oder zu alt. Das Ergebnis des zweiten Prüfpunkts zählt dann nicht.
- **„Zertifikat ungültig“:** Der Name passt nicht zum Zertifikat oder die Kette ist unvollständig.
