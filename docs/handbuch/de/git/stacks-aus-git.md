---
title: Stacks aus Git deployen
summary: Verbinde einen Stack mit einem Git-Repository. CON10ER holt die compose.yaml von dort und deployt auf Wunsch automatisch.
order: 10
runtimes: [docker]
related: [git/zugangsdaten, git/webhooks, git/zurueckschreiben, stacks/deploy-und-rollback]
open_in: /stacks
open_in_label: Stacks
keywords: [git, github, gitlab, gitea, forgejo, repository, gitops, abrufen, auto-deploy, polling]
updated: 0.2.0
questions: Wie verbinde ich meinen Stack mit GitHub? | Was passiert mit meinen lokalen Änderungen beim Abruf?
---

Liegt deine `compose.yaml` in einem Git-Repository, kann CON10ER sie von dort holen. So hast du eine Quelle für alle Änderungen und siehst im Repository, wer was geändert hat.

## Stack verbinden {#verbinden}

1. Öffne den Stack und wähle den Reiter **Git**.
2. Gib die **Repository-URL** ein: `https://…`, `ssh://…` oder `git@host:pfad`.
3. Optional: **Branch oder Tag** (leer heißt Standard-Branch), **Pfad der Compose-Datei** (Standard `compose.yaml`) und **Pfad der .env-Datei**.
4. Für private Repositories wählst du **Zugangsdaten**, siehe [Zugangsdaten](hb:git/zugangsdaten).
5. Klicke auf **Verbinden**.

## Abrufen und deployen {#abrufen}

- **Jetzt abrufen** holt den neuesten Stand in den Entwurf. Deployt wird noch nicht.
- **Abrufen und deployen** holt den Stand und deployt ihn gleich. Die Revision bekommt den Kommentar `Git <commit>`.

> [!HINWEIS]
> Hast du den Entwurf im Editor geändert, überschreibt ein Abruf ihn nicht einfach. CON10ER meldet „lokale Änderungen“ und zeigt dir den neuen Stand. Du entscheidest, ob du verwirfst oder behältst.

## Automatisch aktualisieren {#automatisch}

- **Regelmäßig prüfen:** CON10ER fragt in einem Abstand ab 60 Sekunden nur den Stand des Branches ab und lädt nur bei neuen Commits.
- **Webhook:** Der Git-Host meldet Pushes sofort, siehe [Webhooks](hb:git/webhooks).
- **Automatisch deployen:** Neue Commits werden sofort deployt. Ohne diese Option landen sie nur im Entwurf.

## Private Netze {#private-netze}

Repositories in privaten Netzen (etwa ein Gitea im Heimnetz) sind zum Schutz gesperrt. Erlaube sie mit `CON10ER_GIT_ALLOW_PRIVATE=true`.
Die Einstellung gilt auch für die Schnittstelle deines Git-Anbieters (Pull Requests) und für Weiterleitungen. Metadaten-Adressen von Cloud-Anbietern bleiben immer gesperrt.

## Grenzen {#grenzen}

CON10ER lädt Repositories bis 100 MiB (gepackt, ohne ältere Commits) und 256 MiB (entpackt). Größere passen nicht: Lege die Compose-Dateien in ein eigenes Repository. Es laufen höchstens vier Abrufe zugleich, zwei je Mandant; weitere warten kurz.
