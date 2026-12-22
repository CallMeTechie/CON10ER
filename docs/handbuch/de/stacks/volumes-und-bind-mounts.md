---
title: Volumes und Bind-Mounts
summary: Wo die Daten deiner Stacks liegen, wann du Volumes und wann Bind-Mounts nimmst und wohin relative Pfade auf dem Host zeigen.
order: 50
runtimes: [docker]
related: [backups/richtlinien, container/dateien, stacks/was-ist-ein-stack]
open_in: /volumes
open_in_label: Volumes
keywords: [volume, bind-mount, bind mount, daten, persistenz, pfad, stacks verzeichnis, /opt/con10er/stacks]
updated: 0.2.0
---

Container sind austauschbar, deine Daten nicht. Damit sie ein Update überleben, liegen sie außerhalb des Containers: in einem **Volume** oder einem **Bind-Mount**.

## Volumes {#volumes}

Ein benanntes Volume verwaltet Docker selbst. Du gibst nur einen Namen an:

```yaml compose.yaml
services:
  db:
    image: postgres:17
    volumes:
      - db-data:/var/lib/postgresql/data
volumes:
  db-data:
```

Volumes sind die beste Wahl für Datenbanken und alles, was die Anwendung selbst schreibt. CON10ER sichert sie mit einer Backup-Richtlinie.

## Bind-Mounts {#bind-mounts}

Ein Bind-Mount bindet ein Verzeichnis des Hosts ein, etwa `./config:/config`. Das ist praktisch für Konfigurationsdateien, die du auf dem Host bearbeitest.

## Wohin relative Pfade zeigen {#pfade}

Relative Pfade wie `./config` zeigen auf dem Ziel-Host auf `/opt/con10er/stacks/<stack>/config`. Das Verzeichnis lässt sich mit `CON10ER_STACKS_HOST_DIR` ändern. Es muss auf dem jeweiligen Host existieren und die Dateien enthalten.

Diese Pfade liest Docker auf dem Ziel-Host. Anders ist es bei `env_file`, `label_file` und `build`: Compose läuft auf dem CON10ER-Server und liest sie dort. Aus Sicherheitsgründen sind dafür nur Pfade im Verzeichnis des Stacks erlaubt, ohne Variablen. `include`, `extends` mit `file` und `provider` sind gesperrt. Trage Werte am einfachsten direkt im Reiter `.env` oder als Secret ein.

> [!TIPP]
> Auch Bind-Mounts kannst du sichern: In einer Backup-Richtlinie wählst du die Bind-Mounts eines Stacks einzeln aus, siehe [Backup-Richtlinien](hb:backups/richtlinien).
