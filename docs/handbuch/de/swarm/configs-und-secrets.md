---
title: Netzwerke, Configs und Secrets
summary: Overlay-Netzwerke anlegen und Configs und Secrets für Services im Swarm verwalten. Werte von Secrets zeigt niemand wieder an.
order: 30
runtimes: [swarm]
related: [swarm/stacks, swarm/services, hosts/swarm]
open_in: /swarm/configs
open_in_label: Configs & Secrets
keywords: [overlay, netzwerk, attachable, verschlüsselt, config, secret, passwort, /run/secrets, docker secret create, docker config create]
updated: 0.2.0
questions: Wie lege ich ein Secret im Swarm an? | Kann ich den Wert eines Secrets ansehen? | Wofür brauche ich ein Overlay-Netzwerk?
---

## Overlay-Netzwerke {#netzwerke}

Ein **Overlay-Netzwerk** verbindet Services über alle Nodes hinweg. Jeder Stack bekommt automatisch sein eigenes Netz `<stack>_default`. Ein eigenes Netz brauchst du, wenn Services aus verschiedenen Stacks miteinander sprechen sollen.

Unter **Netzwerke** siehst du alle Swarm-Netze mit Subnetz und den Services, die daran hängen. [In CON10ER öffnen: Netzwerke](app:/swarm/networks) Mit **Overlay-Netzwerk anlegen** legst du eins an:

- **Attachable:** Auch einzelne Container, die nicht zu einem Service gehören, dürfen beitreten.
- **Intern:** Das Netz hat keinen Zugang nach außen.
- **Verschlüsselt:** Der Verkehr zwischen den Nodes läuft über IPsec. Das kostet etwas Leistung.
- **Subnetz:** optional, zum Beispiel `10.20.0.0/24`. Ohne Angabe wählt der Swarm eins.

Im Stack nutzt du ein solches Netz als `external: true`. Entfernen geht nur, wenn kein Service mehr daran hängt. Das Netz `ingress` gehört dem Swarm und lässt sich nicht entfernen.

## Configs {#configs}

Eine **Config** ist eine Datei, die der Swarm in die Container legt, zum Beispiel eine `nginx.conf`. Configs sind nicht geheim und unveränderlich: Für eine neue Fassung legst du eine neue Config mit neuem Namen an.

Unter **Configs & Secrets** klickst du auf **Config anlegen**, gibst Namen und Inhalt ein und speicherst. [In CON10ER öffnen: Configs & Secrets](app:/swarm/configs) Die Liste zeigt, welche Services eine Config nutzen.

## Secrets {#secrets}

Ein **Secret** ist ein geheimer Wert wie ein Datenbank-Passwort. Der Swarm speichert ihn verschlüsselt und legt ihn nur in die Container der Services, die ihn nutzen, unter `/run/secrets/<name>`.

1. Klicke auf **Secret anlegen**.
2. Gib einen Namen ein, zum Beispiel `db_password`, und den Wert.
3. Speichere. CON10ER schickt den Wert an den Swarm und behält ihn nicht.

> [!ACHTUNG]
> Den Wert eines Secrets kann danach niemand mehr ansehen, auch nicht in CON10ER oder mit der Docker-CLI. Im Audit-Log steht nur, dass das Secret angelegt wurde und wie groß es ist. Bewahre den Wert also an anderer Stelle auf, etwa in deinem Passwort-Manager.

Im Stack nutzt du das Secret so:

```yaml docker-stack.yml
services:
  db:
    image: postgres:17-alpine
    environment:
      POSTGRES_PASSWORD_FILE: /run/secrets/db_password
    secrets:
      - db_password
secrets:
  db_password:
    external: true
```

Configs und Secrets lassen sich nur entfernen, wenn kein Service sie mehr nutzt. Anlegen und Entfernen braucht das Recht `swarm:manage`.
