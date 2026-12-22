---
title: Benutzer und Rollen
summary: Wer darf was? Rollen bündeln Rechte, Rollenbindungen vergeben sie für alle Hosts oder einzelne Umgebungen – auch an Gruppen.
order: 10
related: [zugriff/dienstkonten-und-tokens, zugriff/zwei-faktor, zugriff/oidc-ldap, zugriff/audit-log]
open_in: /settings/tenant/users
open_in_label: Benutzer & Rollen
keywords: [benutzer, rollen, e-mail, anmeldename, einladung, rechte, berechtigung, rbac, gruppe, rollenbindung, administrator, operator, deployer, betrachter, auditor]
updated: 0.10.0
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

Die **E-Mail-Adresse ist der Anmeldename**. Einen eigenen Benutzernamen gibt es nicht mehr.

1. Öffne **Einstellungen › Mandant › Benutzer & Rollen › Benutzer** und wähle **Benutzer anlegen**. [In CON10ER öffnen: Benutzer](app:/settings/tenant/users?tab=users)
2. Trage **E-Mail-Adresse**, **Anzeigename**, gegebenenfalls den **Mandanten** und die **Rolle** ein. Die Rolle gilt wie eine Bindung für alle Hosts. Jede Adresse gehört auf dem Server zu genau einem Konto; Groß- und Kleinschreibung zählen nicht.
3. Wähle, wie die Person ihr Passwort bekommt:
   - **Einladung per E-Mail senden** (empfohlen): Die Person legt das Passwort über einen Link selbst fest. Der Link gilt **7 Tage** und nur einmal; mit dem Klick ist die Adresse auch bestätigt. Dafür muss der E-Mail-Versand eingerichtet sein.
   - **Passwort jetzt festlegen**: für Konten ohne Postfach oder ohne E-Mail-Versand. Mit **beim ersten Anmelden ändern** muss die Person vor allem anderen ein eigenes Passwort setzen.

Ein Klick auf den Namen öffnet das Profil mit Rollen, Gruppen und Vier-Augen-Einstellungen. Konten aus OIDC oder LDAP legt CON10ER bei der ersten Anmeldung selbst an.

## Die Benutzerliste {#liste}

Die Spalte **E-Mail-Adresse · Anmeldung** zeigt, wie sich jedes Konto anmeldet:

| Anzeige | Bedeutung |
|---|---|
| bestätigt | meldet sich mit dieser Adresse an |
| Einladung offen · noch n Tage | das Passwort ist noch nicht gesetzt; im Menü ⋯ sendest du die Einladung erneut |
| Einladung abgelaufen | der Link gilt nicht mehr; **Einladung erneut senden** |
| E-Mail fehlt | meldet sich mit dem alten Benutzernamen an, bis eine Adresse ergänzt ist |
| doppelt | mehrere Konten haben dieselbe Adresse; alle melden sich mit dem Benutzernamen an, bis du bei einem die Adresse änderst |

Eine Hinweisleiste über der Liste nennt die Konten, die sich noch nicht mit E-Mail anmelden können; **Nur diese zeigen** filtert auf sie.

## Umstellung auf Anmeldung mit E-Mail (0.10.0) {#umstellung}

Nach dem Update auf 0.10.0 gilt:

- Konten mit **eindeutiger Adresse** melden sich sofort mit der E-Mail-Adresse an. Der alte Benutzername funktioniert im selben Feld noch **90 Tage** nach dem Update, danach nur noch die Adresse.
- Konten **ohne Adresse** melden sich ohne Frist mit dem Benutzernamen an, bis eine Adresse eingetragen ist – vom Admin oder von der Person selbst unter **Profil & E-Mail**.
- Bei **gleicher Adresse in mehreren Konten** legt CON10ER nichts zusammen und wählt kein Konto aus. Alle melden sich weiter mit dem Benutzernamen an, bis ein Admin eine Adresse ändert.
- **OIDC/LDAP**, **Passkeys** und der **zweite Faktor** bleiben unverändert.

Plattform-Admins sehen nach dem Update einmal einen Hinweis mit diesen Zahlen und den betroffenen Konten; Adressen lassen sich dort direkt ergänzen.

## Nur für bestimmte Hosts {#umgebung}

Soll jemand nur auf einem Host arbeiten, gib ihm global die Rolle **Betrachter** und lege unter **Einstellungen › Mandant › Benutzer & Rollen › Rollenbindungen** eine Bindung an: Benutzer oder Gruppe, Rolle **Operator**, Umgebung `web-01`. [In CON10ER öffnen: Zugriff](app:/settings/tenant/users?tab=bindings)

## Gruppen {#gruppen}

Unter **Einstellungen › Mandant › Benutzer & Rollen › Gruppen** fasst du Benutzer zusammen und bindest Rollen an die ganze Gruppe. Mit OIDC oder LDAP können Gruppen bei jeder Anmeldung automatisch gefüllt werden.

Niemand vergibt mehr, als er selbst hat: Mit `user:manage` verwaltest du nur Konten, Rollen und Gruppen, deren Rechte du alle auch besitzt. Das gilt für Rollen, Gruppen, Einladungen, Passwörter, E-Mail-Adressen und API-Tokens. Sonst meldet CON10ER, dass du keine Berechtigungen vergeben kannst, die du selbst nicht hast.

> [!TIPP]
> Gib so wenig Rechte wie möglich. Arbeite selbst im Alltag mit einem Operator-Konto und nutze das Administrator-Konto nur zum Verwalten.
