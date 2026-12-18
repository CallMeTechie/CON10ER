---
title: Zugangsdaten für private Repositories
summary: Lege ein Token oder einen SSH-Schlüssel für private Repositories an. Den öffentlichen Schlüssel kann CON10ER selbst erzeugen.
order: 20
related: [git/stacks-aus-git, git/zurueckschreiben, tresor/ueberblick, backups/ziele#schluessel]
open_in: /settings/tenant/tresor?art=git
open_in_label: Tresor › Git
keywords: [git zugangsdaten, deploy key, ssh-schlüssel, token, https, known_hosts, privat, schlüssel erzeugen]
updated: 0.5.0
---

Öffentliche Repositories brauchen keine Zugangsdaten. Für private legst du im **Tresor** einen Eintrag der Art **Git-Zugang** an (bis 0.4 hieß das „Git-Zugangsdaten“). Werte werden verschlüsselt gespeichert und nie wieder angezeigt. [In CON10ER öffnen: Tresor](app:/settings/tenant/tresor?art=git)

## HTTPS mit Token {#https}

Erzeuge beim Git-Host ein Zugriffstoken mit Lesezugriff auf das Repository. Im Tresor wählst du bei **Anmeldung per** die Option **HTTPS mit Token** und gibst Benutzername und Token ein. Leer bedeutet Benutzer `git`; GitLab erwartet bei Tokens oft `oauth2`.

## SSH-Schlüssel {#ssh}

1. Wähle bei **Anmeldung per** die Option **SSH-Schlüssel** und dann **Schlüsselpaar erzeugen**. CON10ER erzeugt ein Ed25519-Paar.
2. Kopiere den öffentlichen Schlüssel von der Seite des Eintrags.
3. Trag ihn beim Git-Host als Deploy-Key ein, für reines Abrufen nur lesend.
4. Optional: Hinterlege die Host-Schlüssel des Git-Hosts (`known_hosts`).

Alternativ fügst du einen vorhandenen privaten Schlüssel ohne Passphrase ein.

> [!ACHTUNG]
> Ohne hinterlegte Host-Schlüssel akzeptiert CON10ER jeden SSH-Host-Schlüssel. Ermittle sie mit `ssh-keyscan github.com` und vergleiche sie mit den Angaben des Anbieters.

## Schreibrechte für das Zurückschreiben {#schreiben}

Willst du Änderungen aus CON10ER ins Repository zurückschreiben, braucht der Zugang Schreibrechte: ein Token mit Schreibzugriff oder ein Deploy-Key mit „write access“. Siehe [Änderungen zurückschreiben](hb:git/zurueckschreiben).

## Rechte {#rechte}

Einträge im Tresor verwalten darf, wer `vault:manage` hat. Einem Stack Zugangsdaten zuweisen oder die URL eines Stacks mit Zugangsdaten ändern erfordert weiterhin `git:manage` global – so kann niemand mit Rechten nur für einen Host ein Token an einen fremden Server schicken. Siehe [Der Tresor im Überblick](hb:tresor/ueberblick).
