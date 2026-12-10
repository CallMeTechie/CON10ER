---
title: Deploy und Rollback
summary: Was beim Deploy passiert, wie du die Vorschau liest, Images aktualisierst und mit einem Klick zu einer früheren Revision zurückkehrst.
order: 40
runtimes: [docker]
related: [stacks/stack-anlegen, schwachstellen/richtlinien, assistent/regeln]
open_in: /stacks
open_in_label: Stacks
keywords: [deploy, ausrollen, rollback, zurückrollen, revision, vorschau, pull, images aktualisieren, herunterfahren]
updated: 0.2.0
questions: Was passiert bei einem Deploy genau? | Wie rolle ich auf die vorige Version zurück?
---

**Deployen** heißt: CON10ER schreibt die Dateien auf den Host und führt `docker compose up` aus. Jedes erfolgreiche Deploy wird als **Revision** gespeichert.

## Prüfen und deployen {#deploy}

Klicke im Stack auf **Prüfen & deployen**. Bevor etwas passiert, zeigt der Dialog:

1. Ob die Datei gültig ist (Syntax und Schema).
2. Ob die Images gescannt sind und die Scan-Richtlinie erfüllt ist.
3. **Was der Deploy tut:** welche Dienste neu erstellt, aktualisiert oder entfernt werden.

Trage optional einen Kommentar ein, der in der Revision steht. Dann startest du das Deploy und siehst den Fortschritt live.

## Images vorher aktualisieren {#images-laden}

Mit **Images vorher aktualisieren** lädt CON10ER vor dem Start die neuesten Images der verwendeten Tags (`docker compose pull`). Ohne diese Option nutzt Docker die Images, die schon auf dem Host liegen.

> [!TIPP]
> Feste Tags wie `postgres:17.2` machen Deploys vorhersehbar. Mit `latest` weißt du nie genau, welche Version kommt.

## Revisionen und Rollback {#rollback}

Unter **Historie** siehst du alle Revisionen mit Zeit, Person und Kommentar. Mit **Rollback** deployst du eine ältere Revision erneut. Sie wird dabei als neue Revision gespeichert, und der Entwurf im Editor bekommt ihren Inhalt.

> [!ACHTUNG]
> Ein Rollback setzt nur die Compose-Datei zurück, nicht die Daten in Volumes. Hat ein Update die Datenbank umgebaut, brauchst du dafür ein Backup.

## Weitere Aktionen {#aktionen}

- **Images aktualisieren:** lädt die neuesten Images (`docker compose pull`). Sie wirken ab dem nächsten Deploy oder mit **Neu erstellen**.
- **Neu erstellen:** erstellt die Container der aktiven Revision neu, etwa nach einem Image-Update.
- **Herunterfahren:** entfernt Container und Netzwerke (`docker compose down`). Der Stack bleibt in CON10ER erhalten.
- **Stack löschen …:** entfernt den Stack aus CON10ER, auf Wunsch vorher heruntergefahren und mit benannten Volumes.
