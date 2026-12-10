---
title: Was ist ein Stack?
summary: Ein Stack ist eine Anwendung aus mehreren Containern, beschrieben in einer compose.yaml. CON10ER startet, aktualisiert und stoppt sie gemeinsam.
order: 10
runtimes: [docker, podman, swarm]
related: [stacks/stack-anlegen, stacks/volumes-und-bind-mounts, git/stacks-aus-git, glossar/begriffe#dienst]
open_in: /stacks
open_in_label: Stacks
keywords: [compose, docker compose, anwendung, projekt, dienst, service]
updated: 0.2.0
questions: Wie mache ich aus meinem docker run einen Stack? | Leg mir einen Stack für Nextcloud an
---

Ein Stack ist eine Anwendung, die aus mehreren Containern besteht, zum Beispiel ein Online-Shop aus Webserver, Programm und Datenbank. Du beschreibst alles in einer einzigen Datei, der **compose.yaml**. CON10ER startet, aktualisiert und stoppt die Container dann gemeinsam.

## So hängt alles zusammen {#zusammenhang}

![Eine Datei beschreibt den Stack. Jeder Dienst wird zu einem oder mehreren Containern auf dem Host. Daten liegen in Volumes und überleben einen Neustart.](stack-de.svg)

## Warum Stacks? {#warum}

- **Alles an einem Ort:** Ports, Variablen und Volumes stehen in einer Datei.
- **Wiederholbar:** Dieselbe Datei läuft auf jedem Host gleich.
- **Rückgängig machen:** Jedes Deploy ist eine Revision, du kannst zurückrollen.

## Deinen ersten Stack anlegen {#anlegen}

1. Öffne **Stacks** und wähle **Neuer Stack**. [In CON10ER öffnen: Stacks](app:/stacks)
2. Gib einen Namen ein und wähle den Host, auf dem der Stack laufen soll.
3. Füge deine **compose.yaml** ein oder starte mit dem Beispiel unten.
4. Klicke auf **Prüfen & deployen**. CON10ER zeigt dir vorher, was passiert.

> [!TIPP]
> Du musst kein YAML schreiben: Im Tab **Grafisch** legst du Dienste per Klick an. CON10ER schreibt die Datei für dich.

```yaml compose.yaml · kleinstes Beispiel
services:
  web:
    image: nginx:1.27-alpine
    ports: ["8080:80"]
```

> [!ACHTUNG]
> Deine Daten liegen in **Volumes**. Wenn du einen Stack löschst, bleiben sie erhalten, außer du hakst beim Löschen ausdrücklich „Benannte Volumes auch löschen“ an. Mach vorher ein Backup.
