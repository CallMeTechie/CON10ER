---
title: Services
summary: Services im Swarm ansehen, skalieren, auf ein neues Image aktualisieren, zurückrollen und die Logs aller Tasks live lesen.
order: 10
runtimes: [swarm]
related: [hosts/swarm, swarm/stacks, swarm/configs-und-secrets]
open_in: /swarm/services
open_in_label: Services
keywords: [service, task, replicas, skalieren, rolling update, rollback, zurückrollen, update pausiert, global, replicated, service logs]
updated: 0.2.0
questions: Wie skaliere ich einen Service? | Wie rolle ich ein Update zurück? | Warum steht „Task startet nicht“?
---

Ein **Service** beschreibt, welches Image wie oft im Swarm laufen soll. Jede laufende Kopie heißt **Task**. Der Swarm verteilt die Tasks auf die Nodes und startet sie neu, wenn einer ausfällt.

## Die Seite Services {#seite}

Wähle oben im Umschalter deinen Swarm und klicke auf **Services**. [In CON10ER öffnen: Services](app:/swarm/services)

- **Oben** siehst du bis zu drei Nodes mit Zustand, Verfügbarkeit und reservierten Ressourcen. Daneben stehen die Stacks mit ihrer Revision.
- **Die Tabelle** zeigt jeden Service mit Stack, Image, Replicas (laufend/gewünscht), veröffentlichten Ports und dem Stand des letzten Updates. Das Suchfeld filtert nach Service, Image und Stack.
- **Unten** stehen der gewählte Service mit seinen Tasks und rechts seine Logs. Klicke einen Service in der Tabelle an, um ihn zu wählen.

Die Seite aktualisiert sich alle fünf Sekunden.

## Was die Spalte Update bedeutet {#update-status}

| Anzeige | Bedeutung |
|---|---|
| **aktuell** | Alle Tasks laufen mit dem aktuellen Stand. |
| **Update läuft · 2 von 3** | Der Swarm tauscht die Tasks nacheinander aus; zwei laufen schon mit dem neuen Stand. |
| **Update pausiert** | Ein neuer Task ist ausgefallen und der Service ist auf „bei Fehler pausieren“ eingestellt. |
| **Rollback läuft** | Der Swarm kehrt zum vorherigen Stand zurück. |
| **zurückgerollt · 12:40** | Das letzte Update wurde zurückgerollt, von dir oder automatisch. |
| **Task startet nicht** | Weniger Tasks laufen als gewünscht und ein Task ist in den letzten Minuten gescheitert. Der Grund steht als Tooltip und in der Task-Liste. |

Häufige Gründe für „Task startet nicht“ sind ein Image, das der Node nicht laden kann, ein belegter Port oder eine Platzierungsregel, die kein Node erfüllt.

## Skalieren und Image aktualisieren {#aendern}

Im Bereich unter der Tabelle stellst du bei **Skalieren** mit − und + die Zahl der Replicas ein. Bei **Image aktualisieren** trägst du ein neues Image ein, zum Beispiel `ghcr.io/acme/web-api:3.2.1`. **Anwenden** übernimmt beides.

Ein neues Image rollt der Swarm nach den Update-Einstellungen des Services aus. Die Zeile unter dem Namen fasst sie zusammen, etwa „Rolling Update · parallel 1 · Pause 10 s · bei Fehler zurückrollen“. Diese Einstellungen legst du im Stack fest, unter `deploy.update_config`.

Globale Services laufen auf jedem Node genau einmal. Sie lassen sich nicht skalieren.

## Zurückrollen, fortsetzen, neu starten {#zurueckrollen}

- **Zurückrollen auf 3.2.0** setzt den Service auf den vorherigen Stand zurück. Der Knopf erscheint, sobald es einen vorherigen Stand gibt.
- **Update fortsetzen** erscheint, wenn der Swarm ein Update pausiert hat. Danach zeigt Zurückrollen auf den Stand, der gerade pausiert ist. Willst du zum alten Image zurück, rolle also vorher zurück.
- **Neu starten** ersetzt alle Tasks nacheinander durch neue mit denselben Einstellungen, etwa um geänderte Configs zu laden.

> [!HINWEIS]
> Ein laufendes Update lässt sich über die Docker-API nicht anhalten. Pausiert wird es nur vom Swarm selbst, wenn ein neuer Task scheitert und `failure_action: pause` gilt.

## Tasks und Logs {#logs}

Die Task-Liste zeigt jeden Task mit Node, Zustand, Image-Version und wie lange er schon in diesem Zustand ist. Dazu kommen die drei zuletzt beendeten Tasks, etwa die, die ein Update gerade ersetzt hat.

Rechts laufen die **Logs aller Tasks** live mit, die neuesten oben. Jede Zeile beginnt mit dem Task, zum Beispiel `web_api.2`. Mit **Task wählen** siehst du nur einen Task, **Herunterladen** speichert die Logs als Textdatei. Für Logs brauchst du das Recht `container:logs`.

## Service anlegen und entfernen {#anlegen}

Mit **Service anlegen** startest du ein einzelnes Image als Service: Name, Image, Modus, Replicas, ein veröffentlichter Port (`8080:80`), Umgebungsvariablen und Overlay-Netzwerke. Für mehrere zusammengehörige Services deployst du besser einen [Stack](hb:swarm/stacks).

Den Papierkorb neben dem Namen eines Services nutzt du zum Entfernen. Gehört der Service zu einem Stack, legt ihn das nächste Deploy des Stacks wieder an.
