---
title: GitHub-Token für den Assistenten
summary: So lässt du den KI-Assistenten und MCP-Clients sicher mit GitHub arbeiten – Repos lesen und Pull Requests vorschlagen, ohne dass sie den Token je sehen.
order: 30
related: [tresor/ueberblick, zugriff/vier-augen, assistent/freigaben, mcp/werkzeuge]
open_in: /settings/tenant/tresor/neu
open_in_label: Neuer Eintrag
keywords: [github, token, fine-grained, personal access token, pull request, pr, branch, repository, ki, assistent, mcp, claude code, freigabe, main, c10/, github.repo.read, github.file.read, github.pull_request.create, github.pull_request.status]
updated: 0.5.0
---

Mit einem GitHub-Token aus dem Tresor kann der Assistent Repositories und Dateien lesen und Änderungen als **Pull Request** vorschlagen – im eingebauten Chat und über MCP (z. B. Claude Code). Der Token bleibt dabei auf dem Server: CON10ER setzt ihn erst beim Aufruf von GitHub ein. Der Assistent, MCP-Clients und der Anbieter des Modells sehen ihn nie.

## Was der Assistent damit darf {#werkzeuge}

| Werkzeug | Was es tut | Freigabe |
|---|---|---|
| `github.repo.read` | Repositories auflisten, die der Token sieht; Infos und Branches eines Repositorys | nein |
| `github.file.read` | eine Textdatei lesen (höchstens 1 MiB) | nein |
| `github.pull_request.status` | Stand eines Pull Requests und seiner Checks | nein |
| `github.pull_request.create` | Branch anlegen, Dateien ändern, Pull Request öffnen | ja |

Schreiben geht **nie direkt auf den Standard-Branch** (meist `main`): CON10ER legt immer einen eigenen Branch `c10/…` an, committet dort und öffnet einen Pull Request. Den Merge machst du selbst auf GitHub. Versucht jemand, direkt auf `main` zu schreiben, blockiert CON10ER das und vermerkt es im Nutzungsprotokoll als **blockiert**.

## 1. Token bei GitHub anlegen {#token}

Nimm einen **Fine-grained Token** – er gilt nur für die Repositories und Rechte, die du auswählst.

1. Öffne auf GitHub **Settings › Developer settings › Personal access tokens › Fine-grained tokens** und klicke auf **Generate new token**.
2. Gib einen Namen ein, z. B. `CON10ER Assistent`, und wähle ein **Ablaufdatum** (z. B. 90 Tage).
3. Wähle unter **Resource owner** dein Konto oder deine Organisation.
4. Wähle unter **Repository access** die Option **Only select repositories** und nur die Repositories, an denen der Assistent arbeiten soll.
5. Stelle unter **Permissions › Repository permissions** ein:
   - **Contents: Read and write** (Dateien lesen und auf dem neuen Branch ändern),
   - **Pull requests: Read and write** (Pull Requests öffnen und ansehen),
   - **Metadata: Read-only** setzt GitHub automatisch.
   Alles andere bleibt auf **No access**. Soll der Assistent nur lesen, reicht **Contents: Read-only**.
6. Klicke auf **Generate token** und kopiere den Token. GitHub zeigt ihn nur einmal.

> [!TIPP]
> Schütze `main` zusätzlich auf GitHub mit einer **Branch protection rule** („Require a pull request before merging“). Dann kommt auch von anderer Seite nichts ohne Pull Request auf `main`.

## 2. Token in den Tresor eintragen {#eintragen}

1. Öffne **Einstellungen › Mandant › Tresor** und klicke auf **Neuer Eintrag**. [In CON10ER öffnen: Neuer Eintrag](app:/settings/tenant/tresor/neu)
2. Wähle als Art **Git-Zugang** (Anmeldung **HTTPS mit Token**) oder **Token**.
3. Gib einen Namen ein, z. B. `GitHub CallMeTechie (Token)`, und füge den Token als Wert ein. Trag das Ablaufdatum von GitHub unter **Läuft ab am** ein, dann erinnert CON10ER dich rechtzeitig.

## 3. Ziele festlegen {#ziele}

Trag unter **Erlaubte Ziele** `api.github.com` ein (und `github.com`, wenn Stacks den Eintrag auch für Git-Abrufe nutzen). Der Assistent und MCP dürfen den Token nur an diese Hosts schicken. Ohne `api.github.com` lehnt CON10ER jede Nutzung durch die GitHub-Werkzeuge ab.

## 4. KI-Nutzung einstellen {#ki}

1. Wähle unter **Nutzung durch KI** **Nur lesen** (nur die lesenden Werkzeuge) oder **Lesen und schreiben** (auch Pull Requests).
2. Wähle unter **Erlaubt für**, ob der eingebaute Assistent, MCP-Verbindungen oder beide den Eintrag nutzen dürfen.
3. Lass **Schreibaktionen brauchen Freigabe** eingeschaltet.
4. Klicke auf **Eintrag speichern**.

Im Eintrag steht danach unter **Verwendet von › KI-Werkzeuge**, was der Assistent damit tun darf.

## 5. Freigabe {#freigabe}

Ein Pull Request läuft erst, wenn ihn ein Mensch freigibt. CON10ER zerlegt ihn in drei Schritte: Branch `c10/…` vom Standard-Branch anlegen, Dateien dort ändern, Pull Request öffnen. Die Freigabe zeigt Repository, Branch, die Änderung Zeile für Zeile und welchen Tresor-Eintrag CON10ER einsetzt.

- **Im Chat** gibst du selbst frei, wenn du die nötigen Rechte hast (`git:manage` und `approval:decide`) – der Assistent handelt in deinem Auftrag. Die Karte zeigt danach den Link zum Pull Request.
- **Über MCP** gibt es keine Karte: Das Werkzeug antwortet mit **Freigabe angefragt**, der ID und dem Link zur Freigabe. Eine Person entscheidet im **Eingang** oben rechts (oder unter **Freigaben**); der MCP-Client fragt den Stand mit `get_approval` ab und bekommt nach der Ausführung nur das Ergebnis – den Link zum Pull Request.
- **Vier Augen:** Schaltest du unter **Einstellungen › Mandant › Freigaben & Vier-Augen** die Regel **KI-Schreibaktionen mit Tresor-Zugang** ein, muss bei Einträgen mit **Schreibaktionen brauchen Freigabe** eine zweite Person freigeben – nie die, die gefragt hat. Siehe [Vier-Augen-Freigaben](hb:zugriff/vier-augen).

Hat sich eine Datei auf `main` geändert, seit der Plan vorgeschlagen wurde, bricht CON10ER ab, statt eine andere Änderung als die freigegebene zu schreiben.

## Nutzungsprotokoll {#protokoll}

Jede Nutzung steht im **Nutzungsprotokoll** des Eintrags und im Audit-Log (`vault.entry.use`): wer (KI-Assistent mit Person oder MCP-Client), was (z. B. „Pull Request #12 in con10er-shop angelegt“), wohin, ob lesend oder schreibend, das Ergebnis und wer freigegeben hat. Antworten von GitHub, auch Fehlermeldungen, filtert CON10ER, bevor der Assistent sie sieht – der Token taucht nirgends auf.

## GitHub Enterprise {#enterprise}

Die GitHub-Werkzeuge rufen `https://api.github.com` auf. Für GitHub Enterprise Server setzt die Administration `CON10ER_GITHUB_API_URL` (z. B. `https://github.example.com/api/v3`); der Host muss dann unter **Erlaubte Ziele** des Eintrags stehen.
