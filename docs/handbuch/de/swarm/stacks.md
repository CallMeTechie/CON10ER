---
title: Stacks im Swarm
summary: Eine Compose-Datei mit docker stack deploy im Swarm ausrollen, aktualisieren und entfernen.
order: 20
runtimes: [swarm]
related: [swarm/services, hosts/swarm, stacks/was-ist-ein-stack]
open_in: /swarm/stacks
open_in_label: Stacks
keywords: [stack, docker stack deploy, docker stack rm, compose, deploy, replicas, update_config, placement, prune, swarm stack]
updated: 0.2.0
questions: Wie deploye ich einen Stack in den Swarm? | Was unterscheidet Swarm-Stacks von Compose-Stacks?
---

Ein **Stack** im Swarm ist eine Compose-Datei, die mehrere Services, Netzwerke, Configs und Secrets zusammen beschreibt. CON10ER rollt sie mit `docker stack deploy` aus, genau wie auf der Kommandozeile. Jeder Service heißt danach `<stack>_<service>`, zum Beispiel `web_api`.

## Unterschied zu Compose-Stacks {#unterschied}

Auf Docker- und Podman-Hosts startet CON10ER Stacks mit `docker compose` auf einem Rechner. Im Swarm verteilt `docker stack deploy` die Services auf alle Nodes. Deshalb gelten ein paar Regeln:

- Images müssen aus einer Registry kommen; `build:` ignoriert der Swarm.
- Was der Swarm planen soll, steht unter `deploy:`: `replicas`, `mode: global`, `update_config`, `resources` und `placement`.
- Bind-Mounts zeigen auf den Pfad des Nodes, auf dem ein Task gerade läuft. Für Daten nimmst du besser Volumes oder Configs.
- Netzwerke sind automatisch Overlay-Netzwerke über alle Nodes.

## Stack deployen {#deployen}

1. Öffne **Stacks** und klicke auf **Neuer Stack**. [In CON10ER öffnen: Stacks](app:/swarm/stacks)
2. Trage einen **Namen** ein: Kleinbuchstaben, Ziffern, `-` und `_`.
3. Schreibe oder füge die **Compose-Datei** ein. CON10ER gibt eine kleine Vorlage vor.
4. Unter **Variablen (.env)** trägst du optional Zeilen wie `API_TAG=3.2.1` ein. In der Datei schreibst du dann `${API_TAG}`.
5. Klicke auf **Deployen**. Darunter siehst du die Ausgabe von `docker stack deploy`.

```yaml docker-stack.yml
services:
  api:
    image: ghcr.io/acme/web-api:${API_TAG}
    deploy:
      replicas: 3
      update_config:
        parallelism: 1
        delay: 10s
        failure_action: rollback
      resources:
        reservations:
          cpus: "0.5"
          memory: 512M
```

Der Knopf **Stack deployen** auf der Seite Services führt ebenfalls hierher. Registry-Zugangsdaten aus CON10ER gibt das Deploy an die Nodes weiter.

> [!TIPP]
> Passwörter gehören nicht in die Variablen, sondern in [Secrets](hb:swarm/configs-und-secrets). Variablen speichert CON10ER zusammen mit der Compose-Datei.

## Stack ändern {#aendern}

Klicke in der Liste auf einen Stack. Der Editor zeigt die Compose-Datei, die du zuletzt aus CON10ER deployt hast. Ändere sie und klicke wieder auf **Deployen**. Der Swarm aktualisiert nur die Services, die sich geändert haben, nach ihren Update-Einstellungen.

Ist **Services entfernen, die nicht mehr in der Datei stehen** angehakt, löscht das Deploy Services, die du aus der Datei genommen hast (`--prune`).

In der Spalte **Deployt** zählt CON10ER die Revision hoch und zeigt, wer wann deployt hat. Stacks, die jemand außerhalb von CON10ER deployt hat, erscheinen als „extern“. Ihre Datei kennt CON10ER nicht. Füge sie einmal ein und deploye, dann pflegst du den Stack ab jetzt hier.

## Stack entfernen {#entfernen}

Der Papierkorb in der Liste ruft `docker stack rm` auf. Das entfernt alle Services, Netzwerke, Configs und Secrets des Stacks. Volumes bleiben auf den Nodes erhalten.

## Rechte und Voraussetzungen {#rechte}

Deployen und Entfernen braucht das Recht `stack:deploy`, Ansehen `swarm:read`. Auf dem Server muss die docker-CLI vorhanden sein. Im Server-Image ist sie enthalten; sonst gibst du den Pfad mit `CON10ER_DOCKER_CLI` an.
