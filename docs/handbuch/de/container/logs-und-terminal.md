---
title: Logs und Terminal
summary: Live-Logs lesen, filtern und herunterladen und eine Shell im Container öffnen, mit Aufzeichnung für das Audit-Log.
order: 20
runtimes: [docker]
related: [container/container, zugriff/host-terminal, zugriff/audit-log]
open_in: /containers
open_in_label: Container
keywords: [logs, protokoll, live, filtern, terminal, shell, exec, bash, aufzeichnung]
updated: 0.2.0
---

Logs zeigen dir, was eine Anwendung gerade tut. Das Terminal öffnet eine Shell im Container, wenn du selbst nachsehen willst.

## Logs lesen {#logs}

1. Öffne den Container und wähle **Logs & Terminal**.
2. Mit **Mitlaufen** siehst du neue Zeilen sofort.
3. Gib im Feld **Filtern** einen Begriff wie `error` ein, um nur passende Zeilen zu sehen.
4. Mit **Herunterladen** speicherst du die Logs als Datei.

Bekannte Secret-Werte aus Stacks werden in Ausgaben an den KI-Assistenten geschwärzt. In deinem Browser siehst du die Logs so, wie der Container sie schreibt.

## Terminal öffnen {#terminal}

Im Terminal wählst du die **Shell** (automatisch bash, sonst sh, oder ein eigener Befehl) und optional den **Benutzer**, etwa `root` oder `1000`. Dafür brauchst du das Recht `container:exec`.

> [!HINWEIS]
> Terminal-Sitzungen werden standardmäßig aufgezeichnet (`CON10ER_TERMINAL_RECORDING`). Wer das Recht `audit:read` hat, spielt sie im Audit-Log ab.

## Wenn der Container nicht läuft {#gestoppt}

Ein Terminal gibt es nur in laufenden Containern. Logs eines gestoppten Containers kannst du weiterhin lesen, das hilft beim Finden der Ursache.
