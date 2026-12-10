---
title: Image-Updates
summary: CON10ER prüft, ob es für deine Images neuere Stände gibt, und kann Stacks automatisch aktualisieren.
order: 50
runtimes: [docker]
related: [schwachstellen/scans, stacks/deploy-und-rollback, betrieb/zeitplaene]
open_in: /images
open_in_label: Images
keywords: [update, image update, neuere version, digest, auto-update, aktualisieren, latest]
updated: 0.2.0
---

Die **Update-Prüfung** fragt bei der Registry nach, ob es unter dem Tag eines Images einen neueren Stand gibt. Dafür wird nur das Manifest abgefragt, nichts heruntergeladen.

## Prüfen {#pruefen}

Klicke unter **Images** auf **Auf Updates prüfen** oder lege einen Zeitplan vom Typ „Image-Update-Prüfung“ an. Ergebnisse: aktuell, Update verfügbar, angepinnt (Digest fest), unbekannt (lokal gebaut) oder Fehler.

## Automatisch aktualisieren {#automatisch}

Der Job-Typ **Stack-Auto-Update** prüft die Images eines Stacks und deployt bei Updates die aktive Revision mit frisch geladenen Images. Der Entwurf bleibt unberührt. Plane ihn zum Beispiel wöchentlich nachts ein.

> [!ACHTUNG]
> Automatische Updates können Anwendungen brechen, etwa bei neuen Hauptversionen. Nutze feste Tags wie `postgres:17` statt `latest` und sichere vorher.

Für jeden neuen Stand gibt es höchstens eine Benachrichtigung `image.update_available`.
