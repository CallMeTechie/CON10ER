---
title: Stack anlegen
summary: Einen neuen Stack anlegen, die compose.yaml schreiben oder einfügen und den Entwurf speichern, bevor du ihn deployst.
order: 20
runtimes: [docker]
related: [stacks/was-ist-ein-stack, stacks/grafischer-editor, stacks/secrets-und-variablen, stacks/deploy-und-rollback]
open_in: /stacks
open_in_label: Stacks
keywords: [neuer stack, anlegen, compose.yaml, entwurf, editor, docker run umwandeln, vorlage]
updated: 0.2.0
questions: Wie mache ich aus meinem docker run einen Stack? | Was bedeuten die Hinweise der Prüfung?
---

Ein Stack beginnt als **Entwurf**. Du kannst ihn in Ruhe bearbeiten und speichern. Erst beim Deploy startet CON10ER die Container.

## Neuen Stack anlegen {#anlegen}

1. Öffne **Stacks** und klicke auf **Neuer Stack**. [In CON10ER öffnen: Stacks](app:/stacks)
2. Gib einen Namen ein. Er wird zum Compose-Projektnamen, also kleingeschrieben und ohne Leerzeichen.
3. Wähle den Host, auf dem der Stack laufen soll.
4. Klicke auf **Stack anlegen**. Der Editor öffnet sich mit dem leeren Entwurf.

## Die compose.yaml schreiben {#compose}

Im Editor schreibst du die Datei mit Syntaxhervorhebung. CON10ER prüft sie während du tippst:

- **Fehler** wie falsche Einrückung oder unbekannte Felder zeigt die Prüfung mit Zeilennummer.
- **Hinweise** warnen vor riskanten Optionen, etwa `privileged: true` oder dem eingebundenen Docker-Socket.

Mit Strg+S speicherst du den Entwurf, mit **Formatieren** rückt CON10ER die Datei sauber ein.

> [!TIPP]
> Du hast einen `docker run`-Befehl? Frag den KI-Assistenten: „Mach aus diesem docker run eine compose.yaml“. Er schlägt dir den Entwurf vor, du prüfst ihn.

## Neben der compose.yaml {#dateien}

- **.env:** Variablen im Format `NAME=Wert`, die Compose in die Datei einsetzt.
- **Secrets:** Passwörter und Schlüssel, verschlüsselt gespeichert, siehe [Secrets und Variablen](hb:stacks/secrets-und-variablen).

## Bestehende Compose-Projekte {#bestehend}

Container, die schon vorher mit `docker compose` gestartet wurden, zeigt CON10ER als nicht verwaltete Compose-Projekte an. Du siehst sie und ihre Container. Bearbeiten und deployen kannst du nur Stacks, die in CON10ER angelegt sind.
