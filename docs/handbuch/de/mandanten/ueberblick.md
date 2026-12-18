---
title: Mandanten im Überblick
summary: Mandanten sind getrennte Organisationen auf einer CON10ER-Instanz – mit eigenen Hosts, Stacks, Benutzern, Domains und eigenem Audit-Log.
order: 10
related: [mandanten/verwalten, mandanten/eigene-ip, zugriff/benutzer-und-rollen]
open_in: /settings/server/tenants
open_in_label: Mandanten
keywords: [mandant, mandanten, tenant, organisation, kunde, plattform, plattform-admin, umschalter, trennung]
updated: 0.4.0
---

Ein **Mandant** ist eine Organisation auf deiner CON10ER-Instanz, zum Beispiel eine Kanzlei oder eine Bäckerei, für die du Server betreibst. Jeder Mandant hat eigene **Hosts, Stacks, Benutzer, Gruppen, Rollen, einen eigenen Tresor (Git- und Registry-Zugangsdaten), Backup-Ziele, Benachrichtigungen, Zeitpläne, Domains, DNS-Zonen, API-Tokens und ein eigenes Audit-Log**. Ein Mandant sieht nie, was einem anderen gehört.

## Plattform-Admins {#plattform}

Wer CON10ER eingerichtet hat, ist **Plattform-Admin**: Er hat eine **globale Bindung** mit dem Recht `tenant:manage` und arbeitet über allen Mandanten. Nur Plattform-Admins

- legen Mandanten an, ändern Kontingente und sperren Mandanten,
- legen Hosts an und **weisen sie zu** – ein Host gehört genau einem Mandanten,
- vergeben eigene IP-Adressen und ändern Einstellungen der ganzen Instanz (Anmeldung, HTTPS, Updates, Registries, Scan-Richtlinien, KI-Assistent).

Alle anderen arbeiten in **ihrem** Mandanten. Ein Administrator eines Mandanten verwaltet dort Benutzer, Gruppen, eigene Rollen, Stacks und Backups, aber keine Hosts.

## Der Umschalter {#umschalter}

Oben in der Seitenleiste steht **Mandant**. Plattform-Admins wählen dort einen Mandanten und sehen CON10ER so, wie er ihn sieht – mit seinen Hosts, Stacks und seinem Audit-Log. **Alle Mandanten** ist die Plattform-Ansicht über alles. Alle anderen sehen dort nur den Namen ihres Mandanten.

API-Tokens sind an den Mandanten gebunden, in dem sie angelegt wurden. Auch der KI-Assistent arbeitet mit seinem Token und bleibt dadurch in seinem Mandanten.

## Bestehende Installationen {#bestand}

Beim Update auf 0.4.0 legt CON10ER den Mandanten **Standard** an. Alle bisherigen Hosts, Stacks, Benutzer und Einstellungen liegen dort; nichts ändert sich für die tägliche Arbeit. Wer bisher die Rolle Administrator hatte, ist Plattform-Admin. Den Namen „Standard“ kannst du ändern.

## Trennung {#trennung}

Die Trennung macht der Server, nicht die Oberfläche: Jede Liste und jeder Zugriff wird auf den aktiven Mandanten gefiltert. Was zu einem anderen Mandanten gehört, gibt es für dich nicht – die Antwort ist „nicht gefunden“. Rollen-Bindungen gelten im ganzen Mandanten oder auf einem Host des Mandanten; **globale Bindungen** (über alle Mandanten) vergeben nur Plattform-Admins.
