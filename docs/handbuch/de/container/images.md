---
title: Images, Netzwerke und Aufräumen
summary: Images laden und entfernen, Netzwerke und Volumes ansehen und Speicherplatz mit „Aufräumen“ freigeben.
order: 40
runtimes: [docker]
related: [schwachstellen/image-updates, schwachstellen/scans, container/dateien]
open_in: /images
open_in_label: Images
keywords: [images, pull, ziehen, netzwerke, volumes, aufräumen, prune, speicherplatz, dangling]
updated: 0.2.0
---

Neben Containern zeigt CON10ER die **Images**, **Netzwerke** und **Volumes** jedes Hosts.

## Images {#images}

Mit **Image ziehen** lädst du ein Image aus einer Registry auf einen Host, etwa `nginx:1.27`. Für private Registries hinterlegst du vorher Zugangsdaten, siehe [Registries](hb:schwachstellen/registries). Ungenutzte Images kannst du entfernen.

## Netzwerke und Volumes {#netzwerke}

Die Listen zeigen, welche Container ein Netzwerk oder Volume nutzen. Nicht mehr benötigte Netzwerke und Volumes kannst du entfernen. Volumes öffnest du mit **Durchsuchen** im [Datei-Browser](hb:container/dateien).

## Aufräumen {#aufraeumen}

**Aufräumen** entfernt auf einem Host, was niemand mehr braucht:

- Images ohne Tag (übrig gebliebene Zwischenstände), auf Wunsch auch ungenutzte Images mit Tag.
- Netzwerke ohne Container.
- Ungenutzte Volumes – auch benannte.

> [!ACHTUNG]
> Gelöschte Volumes und ihre Daten sind weg. Auch Volumes gestoppter oder heruntergefahrener Stacks zählen als ungenutzt. Mach vorher ein Backup.

Regelmäßig aufräumen kannst du mit einem Zeitplan, siehe [Jobs und Zeitpläne](hb:betrieb/zeitplaene).
