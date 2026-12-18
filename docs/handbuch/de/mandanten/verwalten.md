---
title: Mandanten verwalten
summary: Mandanten anlegen, Kontingente setzen, Hosts zuweisen, Personen einladen und Mandanten sperren – als Plattform-Admin.
order: 20
related: [mandanten/ueberblick, mandanten/eigene-ip, hosts/agent]
open_in: /settings/server/tenants
open_in_label: Mandanten
keywords: [mandant anlegen, kontingent, quota, host zuweisen, sperren, einladen, mandanten-admin, lizenz]
updated: 0.4.0
---

Mandanten verwaltest du als Plattform-Admin unter **Einstellungen › Server › Mandanten**.

## Mandant anlegen {#anlegen}

**Mandant anlegen** fragt nach Name, optional einer Kontakt-Adresse und den **Kontingenten**. Die Kennung (z. B. `kanzlei-weber`) entsteht aus dem Namen. Wie viele Mandanten du anlegen kannst, bestimmt deine Lizenz; ist die Grenze erreicht, sagt CON10ER das beim Anlegen.

## Kontingente {#kontingente}

Pro Mandant begrenzt du **Hosts**, **Stacks** und **Speicher** (0 heißt unbegrenzt). Der Speicher zählt die Größe der Backup-Ziele des Mandanten. Wird ein Kontingent überschritten, lehnt CON10ER das Anlegen mit einer klaren Meldung ab, zum Beispiel „Das Stack-Kontingent des Mandanten ist ausgeschöpft (40 von 40 Stacks)“. Bestehendes bleibt immer erhalten. **Kontingent ändern** auf der Seite des Mandanten erhöht es.

## Hosts zuweisen {#hosts}

Ein Host gehört genau einem Mandanten. **Host zuweisen** holt einen Host aus einem anderen Mandanten. Dabei

- ziehen Stacks, Zeitpläne, Backup-Richtlinien, Routen und das Gateway des Hosts mit,
- entfallen Rollen-Zuweisungen auf dem Host (sie gehörten Personen des alten Mandanten),
- verweigert CON10ER den Umzug, solange Stacks Einträge aus dem Tresor (Git-Quelle oder Secrets) oder Backup-Richtlinien Backup-Ziele des alten Mandanten nutzen.

Die Container-Engine des CON10ER-Servers selbst („dieser Server“) bleibt beim Standard-Mandanten: Wer sie steuert, steuert den Server.

## Personen {#personen}

**Einladen** legt eine Person im Mandanten an, meist zuerst den **Mandanten-Admin** (Rolle Administrator im Mandanten). Er verwaltet danach selbst Benutzer, Gruppen und Rollen seines Mandanten. **Entfernen** in derselben Liste löscht ein Konto des Mandanten; als Plattform-Admin kannst du Benutzer eines Mandanten auch aus „Alle Mandanten“ heraus bearbeiten, sperren oder löschen (`/users/{id}`), der Eintrag landet im Audit-Log des Mandanten. Mandanten-Admins sehen nur die Benutzer ihres eigenen Mandanten.

## Als Mandant ansehen und sperren {#sperren}

**Als Mandant ansehen** schaltet deine Sitzung in den Mandanten. **Sperren** hält einen Mandanten an: Seine Personen können nicht mehr arbeiten, seine Tokens werden abgewiesen; Container laufen weiter und keine Daten gehen verloren. Löschen lässt sich nur ein leerer Mandant ohne Hosts und Benutzer.

Jede dieser Aktionen steht im Audit-Log – im Log der Plattform und in dem des Mandanten.
