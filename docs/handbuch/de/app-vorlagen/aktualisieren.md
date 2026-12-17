---
title: Neue Vorlagen-Versionen
summary: Wenn eine Vorlage eine neue Version bekommt, zeigt CON10ER das am Stack – mit dem Diff von compose.yaml und .env. Übernehmen wird eine neue Revision.
order: 30
runtimes: [docker]
related: [app-vorlagen/installieren, stacks/deploy-und-rollback]
open_in: /apps
open_in_label: Apps
keywords: [update, neue version, vorlage aktualisieren, diff, revision, übernehmen, app update]
updated: 0.4.0
questions: Wie aktualisiere ich eine installierte App?
---

CON10ER merkt sich, aus welcher Vorlage und Version ein Stack stammt. Gibt es im Katalog eine neuere Version, steht sie unter **Apps › Neue Versionen** und als Hinweis oben am Stack.

## Änderungen ansehen {#diff}

**Änderungen ansehen** zeigt den Unterschied zwischen dem aktuellen Entwurf und der neuen Version – für `compose.yaml` und `.env`. Deine Werte bleiben, bestehende Geheimnisse auch; braucht die neue Version zusätzliche Geheimnisse, erzeugt CON10ER sie und nennt sie.

Hast du die `compose.yaml` seit der Installation von Hand geändert, warnt CON10ER: Die neue Version ersetzt diese Änderungen. Frühere Revisionen bleiben für ein Rollback.

## Übernehmen {#uebernehmen}

**Übernehmen und deployen** schreibt die neue Version in den Entwurf und deployt ihn als neue Revision – über den normalen Weg mit Scan-Richtlinie und Vier-Augen-Regel. **Nur als Entwurf** ändert nur den Entwurf. Der Assistent prüft neue Versionen mit `app_update_check` und `app_stack_get` und übernimmt sie mit `app_update_apply` als Plan.
