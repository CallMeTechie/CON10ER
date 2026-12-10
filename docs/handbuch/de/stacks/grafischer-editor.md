---
title: Grafischer Editor
summary: Dienste, Volumes und Netzwerke per Klick anlegen und verbinden. CON10ER schreibt die compose.yaml für dich und lässt Kommentare und Reihenfolge stehen.
order: 30
runtimes: [docker]
related: [stacks/stack-anlegen, git/zurueckschreiben, stacks/volumes-und-bind-mounts]
open_in: /stacks
open_in_label: Stacks
keywords: [grafisch, editor, graph, inspektor, dienst hinzufügen, ohne yaml, drag and drop]
updated: 0.2.0
---

Im Tab **Grafisch** siehst du deinen Stack als Bild: Dienste, Volumes und Netzwerke als Kästen, verbunden mit Linien. Du kannst dort auch bearbeiten.

## Hinzufügen {#hinzufuegen}

- **+ Dienst** legt einen neuen Dienst an. Gib Namen und Image ein.
- **+ Volume** und **+ Netzwerk** legen benannte Volumes und Netzwerke an.
- Verbinde einen Dienst mit einem Volume, um es einzubinden.

## Der Inspektor {#inspektor}

Klickst du einen Dienst an, öffnet sich rechts **Dienst bearbeiten**. Dort änderst du:

- Image und Tag
- Ports (**+ Port**) im Format Host-Port zu Container-Port
- Umgebungsvariablen (**+ Variable**)
- Volumes und Netzwerke
- Abhängigkeiten von anderen Diensten
- Die Neustart-Richtlinie, etwa `unless-stopped`

## Was mit deiner Datei passiert {#yaml}

Jede Änderung landet sofort in der `compose.yaml`. Kommentare, Reihenfolge und Formatierung deiner Datei bleiben erhalten. Oben siehst du, wie viele Änderungen im YAML anstehen. Die Position der Kästen merkt sich CON10ER pro Stack.

> [!TIPP]
> Wechsle zwischen **Grafisch** und dem YAML-Editor hin und her. Beide zeigen denselben Entwurf.

Kommt der Stack aus Git, schreibst du die Änderungen mit **Ins Repository übernehmen** zurück, siehe [Änderungen zurückschreiben](hb:git/zurueckschreiben).
