---
title: Zugangsdaten für private Repositories
summary: Lege ein Token oder einen SSH-Schlüssel für private Repositories an. Den öffentlichen Schlüssel kann CON10ER selbst erzeugen.
order: 20
related: [git/stacks-aus-git, git/zurueckschreiben, backups/ziele#schluessel]
open_in: /git-credentials
open_in_label: Git-Zugangsdaten
keywords: [git zugangsdaten, deploy key, ssh-schlüssel, token, https, known_hosts, privat, schlüssel erzeugen]
updated: 0.2.0
---

Öffentliche Repositories brauchen keine Zugangsdaten. Für private legst du unter **Git-Zugangsdaten** einen Eintrag an. Secrets werden verschlüsselt gespeichert und nie wieder angezeigt.

## HTTPS mit Token {#https}

Erzeuge beim Git-Host ein Zugriffstoken mit Lesezugriff auf das Repository. In CON10ER wählst du **HTTPS mit Token**, gibst Benutzername und Token ein. Leer bedeutet Benutzer `git`; GitLab erwartet bei Tokens oft `oauth2`.

## SSH-Schlüssel {#ssh}

1. Wähle **SSH-Schlüssel** und dann **Schlüssel erzeugen**. CON10ER erzeugt ein Ed25519-Paar.
2. Kopiere den öffentlichen Schlüssel.
3. Trag ihn beim Git-Host als Deploy-Key ein, für reines Abrufen nur lesend.
4. Optional: Hinterlege die Host-Schlüssel des Git-Hosts (`known_hosts`).

Alternativ fügst du einen vorhandenen privaten Schlüssel ohne Passphrase ein.

> [!ACHTUNG]
> Ohne hinterlegte Host-Schlüssel akzeptiert CON10ER jeden SSH-Host-Schlüssel. Ermittle sie mit `ssh-keyscan github.com` und vergleiche sie mit den Angaben des Anbieters.

## Schreibrechte für das Zurückschreiben {#schreiben}

Willst du Änderungen aus CON10ER ins Repository zurückschreiben, braucht der Zugang Schreibrechte: ein Token mit Schreibzugriff oder ein Deploy-Key mit „write access“. Siehe [Änderungen zurückschreiben](hb:git/zurueckschreiben).

## Rechte {#rechte}

Zugangsdaten verwalten darf nur, wer `git:manage` global hat. So kann niemand mit Rechten nur für einen Host ein Token an einen fremden Server schicken.
