---
title: Änderungen zurückschreiben
summary: Änderungen aus dem Editor als Commit direkt auf den Branch oder als Pull bzw. Merge Request ins Repository schreiben.
order: 40
related: [git/stacks-aus-git, git/zugangsdaten#schreiben, stacks/grafischer-editor]
keywords: [zurückschreiben, writeback, commit, pull request, merge request, branch, push, ins repository übernehmen]
updated: 0.2.0
---

Kommt ein Stack aus Git und du änderst ihn in CON10ER, zum Beispiel im grafischen Editor, schreibst du die Änderung mit **Ins Repository übernehmen** zurück. So bleibt das Repository die Quelle.

## Zwei Wege {#wege}

- **Direkt auf den Branch committen:** schnell, wenn du allein am Repository arbeitest. Danach gilt der Stack als abgeglichen.
- **Neuer Branch und Pull Request** (GitHub, Gitea, Forgejo) bzw. **Merge Request** (GitLab): gut im Team, weil jemand prüft. Auf Wunsch als Entwurf.

## So gehst du vor {#ablauf}

1. Ändere den Entwurf und klicke auf **Ins Repository übernehmen**.
2. Prüfe den Vergleich mit dem Stand im Repository.
3. Wähle den Weg und gib eine Commit-Nachricht ein. CON10ER schlägt eine vor.
4. Optional: **Nach dem Merge deployen**. Sobald der Merge per Webhook oder Abfrage ankommt, deployt CON10ER.

Geschützte Branches und fehlende Schreibrechte zeigt CON10ER vorher an. Mit SSH-Schlüsseln wird der Branch gepusht, den Request öffnest du dann im Browser.

> [!HINWEIS]
> Wurde die Datei im Repository seit dem letzten Abgleich geändert, warnt CON10ER. Überschreibe sie nur, wenn du sicher bist.
