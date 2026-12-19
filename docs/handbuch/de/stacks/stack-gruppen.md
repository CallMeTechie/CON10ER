---
title: Stack-Gruppen
summary: Stacks, die zusammengehören, zeigst du in einer Gruppe gemeinsam an – etwa CON10ER, Relay und Shop als „CON10ER-Plattform“. Die Gruppe ist nur eine Anzeige, die Stacks bleiben getrennt.
order: 25
runtimes: [docker, podman]
related: [stacks/was-ist-ein-stack, container/container, domains/projekt]
open_in: /stacks
open_in_label: Stacks
keywords: [gruppe, stack-gruppe, gruppieren, zusammengehörig, plattform, projekt, compose-projekt, ordnen, filter, zuklappen, ohne gruppe]
updated: 0.8.1
questions: Wie zeige ich zusammengehörige Stacks gemeinsam an? | Kann ich mehrere Stacks zu einem zusammenfassen? | Ordne con10er-relay der Gruppe CON10ER-Plattform zu
---

Manche Anwendungen bestehen aus mehreren Stacks, die getrennt bleiben sollen, weil sie unabhängig aktualisiert werden – zum Beispiel CON10ER selbst (`con10er`), das Relay (`con10er-relay`) und der Shop (`con10er-shop`). Mit einer **Stack-Gruppe** siehst du sie trotzdem auf einen Blick zusammen.

> [!HINWEIS]
> Eine Gruppe ist **nur eine Anzeige**. Sie fasst keine Stacks zusammen, ändert keine compose.yaml, keine Netzwerke und keine Deploys. Jeder Stack wird weiter einzeln deployt, gestoppt und gelöscht.

## Stack einer Gruppe zuordnen {#zuordnen}

1. Öffne [Stacks](app:/stacks) und wähle den Host.
2. Klicke in der Zeile des Stacks auf **Gruppe** › **Zu Gruppe hinzufügen…**.
3. Wähle eine vorhandene Gruppe aus der Liste oder tippe einen neuen Namen ein, z. B. `CON10ER-Plattform`. Groß- und Kleinschreibung spielen keine Rolle: `con10er-plattform` landet in derselben Gruppe.
4. Klicke auf **Zuordnen**.

Auch Compose-Projekte, die CON10ER nicht verwaltet, lassen sich zuordnen – etwa der Eintrag **CON10ER selbst**, den `install.sh` angelegt hat. Übernimmst du ein solches Projekt später als Stack, behält es seine Gruppe, denn die Zuordnung hängt am Host und am Projektnamen.

Ein Stack ist in höchstens einer Gruppe. **In andere Gruppe verschieben…** wechselt sie, **Aus Gruppe entfernen** nimmt ihn heraus. Eine Gruppe ohne Stacks verschwindet von selbst.

## So sieht die Liste aus {#liste}

Sobald ein Stack des Hosts in einer Gruppe ist, gliedert sich die Liste:

- Jede Gruppe hat eine **Kopfzeile** mit Name, Anzahl der Stacks und einem **Gesamtstatus**. Es zählt der schlechteste Zustand: „1 Fehler“ (letzter Vorgang fehlgeschlagen), „1 teilweise“, „1 gestoppt“, „1 Entwurf“ oder „alle laufen“.
- Ein Klick auf den Namen **klappt die Gruppe zu** oder auf. CON10ER merkt sich das für dein Konto in diesem Browser.
- Stacks ohne Gruppe stehen am Ende unter **Ohne Gruppe**.
- Der Filter **Gruppe: …** zeigt nur eine Gruppe (oder nur die Stacks ohne Gruppe).

Über das Menü **…** in der Kopfzeile benennst du eine Gruppe um oder **löst sie auf**. Beim Auflösen verschwindet nur die Gruppierung; die Stacks bleiben unverändert und stehen danach unter „Ohne Gruppe“.

Im Stack selbst steht die Gruppe als Chip neben dem Namen. Ein Klick darauf öffnet die Stack-Liste mit allen Stacks dieser Gruppe.

## Gruppen über mehrere Hosts {#hosts}

Gruppen gelten für den ganzen Mandanten. Eine Gruppe kann Stacks auf mehreren Hosts enthalten: Ordnest du auf zwei Hosts je einen Stack der Gruppe `CON10ER-Plattform` zu, ist es dieselbe Gruppe. Die Stack-Liste zeigt immer einen Host; die Kopfzeile nennt, wie viele Stacks der Gruppe auf anderen Hosts liegen.

## Container nach Gruppe {#container}

Unter [Container](app:/containers) stellst du **Gruppieren: Gruppe** ein. Die Container stehen dann unter ihrer Gruppe, darin nach Stack: Gruppe › Stack › Container. Voreingestellt bleibt **Gruppieren: Stack**; deine Wahl merkt sich der Browser.

## Rechte, Assistent und API {#rechte}

- Gruppen sehen alle mit `stack:read`; Stacks auf Hosts, die du nicht siehst, zeigt eine Gruppe dir nicht.
- Zuordnen und Entfernen braucht `stack:write` auf dem Host des Stacks; Umbenennen und Auflösen `stack:write` auf allen Hosts mit Stacks der Gruppe.
- Jede Änderung steht im Audit-Log (`stack.group.set`, `stack.group.clear`, `stack.group.rename`, `stack.group.delete`).
- Der Assistent kennt die Werkzeuge `list_stack_groups`, `stack_group_set` („Ordne con10er-relay der Gruppe CON10ER-Plattform zu“), `stack_group_clear`, `stack_group_rename` und `stack_group_delete`.
- REST-API: `GET /stack-groups`, `PUT`/`DELETE /environments/{envId}/compose-projects/{project}/group`, `PATCH`/`DELETE /stack-groups/{groupId}`.

Die Zahl der Stacks im Dashboard und die Lizenzgrenzen zählen weiter jeden Stack einzeln; Gruppen ändern daran nichts.
