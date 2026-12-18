---
title: Eigene Kataloge aus Git
summary: Eigene App-Vorlagen deines Mandanten aus einem Git-Repository – mit Zugangsdaten, optional signiert. Gehört zu Pro.
order: 40
runtimes: [docker]
related: [vorlagen-schreiben/format, vorlagen-schreiben/signieren, git/zugangsdaten, lizenz/editionen]
open_in: /apps
open_in_label: Apps
keywords: [eigener katalog, git katalog, kanzlei-katalog, repository, signatur, öffentlicher schlüssel, nicht signiert, pro, app_catalog_git]
updated: 0.4.0
questions: Wie binde ich unseren eigenen Vorlagen-Katalog ein?
---

Mit der Edition **Pro** (Lizenzwert `app_catalog_git`) bindest du eigene Kataloge aus Git ein. Ein Katalog gehört **einem Mandanten**: Andere Mandanten sehen weder ihn noch seine Vorlagen.

## Katalog hinzufügen {#hinzufuegen}

Unter **Apps › Kataloge › Katalog aus Git hinzufügen** gibst du an:

- **Repository-URL** (https:// oder SSH) und optional **Branch oder Tag**,
- **Verzeichnis**, in dem `catalog.yaml` liegt (leer = Wurzel),
- **Git-Zugänge aus dem Tresor** deines Mandanten für private Repositories (siehe [Zugangsdaten](hb:git/zugangsdaten)),
- optional einen **öffentlichen Signaturschlüssel** (`ed25519:…`).

CON10ER liest das Repository sofort, danach alle sechs Stunden und auf Klick (Pfeil-Symbol). Dafür brauchst du das Recht `git:manage`.

## Signiert oder nicht {#signatur}

Ohne Schlüssel prüft CON10ER keine Signatur. Der Katalog funktioniert, trägt aber sichtbar den Hinweis **nicht signiert**, und jede Vorlage daraus zeigt beim Installieren eine Warnung. Mit Schlüssel nimmt CON10ER den Katalog **nur signiert** an; eine falsche oder fehlende Signatur meldet er, und es bleibt der letzte gültige Stand. Wie du signierst, steht unter [Signieren](hb:vorlagen-schreiben/signieren).

## Ohne Lizenz {#lizenz}

Läuft die Lizenz aus, bleiben eigene Kataloge sichtbar, lassen sich aber nicht mehr ändern, neu lesen oder für neue Installationen nutzen. Installierte Stacks laufen weiter.
