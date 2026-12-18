---
title: Benutzer und Rollen
summary: Wer darf was? Rollen bündeln Rechte, Rollenbindungen vergeben sie für alle Hosts oder einzelne Umgebungen – auch an Gruppen.
order: 10
related: [zugriff/dienstkonten-und-tokens, zugriff/zwei-faktor, zugriff/oidc-ldap, zugriff/audit-log]
open_in: /settings/tenant/users
open_in_label: Benutzer & Rollen
keywords: [benutzer, rollen, rechte, berechtigung, rbac, gruppe, rollenbindung, administrator, operator, deployer, betrachter, auditor]
updated: 0.4.3
questions: Welche Rolle bekommt mein Kollege, der nur deployen soll? | Wie gebe ich jemandem nur Zugriff auf einen Host?
---

CON10ER regelt Zugriff mit **Rollen**. Eine Rolle ist eine Menge von Rechten wie `container:start` oder `stack:deploy`. Jeder Benutzer hat eine Rolle; mit **Rollenbindungen** gibst du zusätzliche Rollen für alle Hosts oder nur für bestimmte Umgebungen.

## Die vordefinierten Rollen {#rollen}

| Rolle | Darf |
|---|---|
| Administrator | alles, inklusive Benutzer, Rollen und Einstellungen (ohne Host-Terminal) |
| Operator | Hosts, Container, Stacks, Jobs, Backups und Dateien betreiben, Freigaben entscheiden; keine Benutzerverwaltung |
| Deployer | Stacks bearbeiten und deployen, Git verbinden, sonst nur lesen; kein Terminal |
| Betrachter | nur lesen, keine Secrets |
| Auditor | lesen plus Audit-Log und Terminal-Aufzeichnungen |
| Assistent | wie Operator, aber ohne Terminal, Dateien, Secret-Werte, Git-, Job- und Backup-Verwaltung; für KI-Assistenten |

Du kannst die Rollen ergänzen oder eigene anlegen. Die Liste aller Rechte zeigt **Einstellungen › Mandant › Benutzer & Rollen › Rollen**.

## Benutzer anlegen {#benutzer}

1. Öffne **Einstellungen › Mandant › Benutzer & Rollen › Benutzer** und lege einen Benutzer an. [In CON10ER öffnen: Benutzer](app:/settings/tenant/users?tab=users) Ein Klick auf den Namen öffnet das Profil mit Rollen, Gruppen und Vier-Augen-Einstellungen.
2. Wähle seine Rolle. Sie gilt wie eine Bindung für alle Hosts.
3. Gib ihm ein vorläufiges Passwort oder lass ihn sich über OIDC/LDAP anmelden.

## Nur für bestimmte Hosts {#umgebung}

Soll jemand nur auf einem Host arbeiten, gib ihm global die Rolle **Betrachter** und lege unter **Einstellungen › Mandant › Benutzer & Rollen › Rollenbindungen** eine Bindung an: Benutzer oder Gruppe, Rolle **Operator**, Umgebung `web-01`. [In CON10ER öffnen: Zugriff](app:/settings/tenant/users?tab=bindings)

## Gruppen {#gruppen}

Unter **Einstellungen › Mandant › Benutzer & Rollen › Gruppen** fasst du Benutzer zusammen und bindest Rollen an die ganze Gruppe. Mit OIDC oder LDAP können Gruppen bei jeder Anmeldung automatisch gefüllt werden.

> [!TIPP]
> Gib so wenig Rechte wie möglich. Arbeite selbst im Alltag mit einem Operator-Konto und nutze das Administrator-Konto nur zum Verwalten.
