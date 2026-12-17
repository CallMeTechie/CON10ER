---
title: Kataloge signieren
summary: Einen Katalog mit ed25519 signieren – Schlüssel erzeugen, signieren, prüfen. Für den offiziellen Katalog und eigene Kataloge.
order: 20
runtimes: [docker]
related: [vorlagen-schreiben/format, app-vorlagen/eigene-kataloge, app-vorlagen/katalog]
open_in: /apps
open_in_label: Apps
keywords: [signieren, signatur, ed25519, schlüssel, sign-catalog, manifest, öffentlicher schlüssel, privater schlüssel]
updated: 0.4.0
questions: Wie signiere ich unseren Katalog?
---

Die Signatur beweist, dass die Vorlagen von dir stammen und unverändert sind. `MANIFEST` listet die SHA-256 jeder Datei des Katalogs, `MANIFEST.sig` enthält die ed25519-Signatur von `MANIFEST`. CON10ER prüft beides: eine Datei mehr, weniger oder anders, und der Katalog gilt als ungültig.

## Schlüssel erzeugen {#schluessel}

Im Repository von CON10ER liegt `scripts/sign-catalog` (braucht Go):

```
scripts/sign-catalog keygen ~/.config/con10er/catalog.key
```

Das Skript schreibt den **privaten Schlüssel** (PKCS#8, nur für dich lesbar) und zeigt den **öffentlichen Schlüssel** `ed25519:…`. Den privaten Schlüssel legt es nie im Repository ab; bewahre ihn sicher auf (Passwort-Manager, Hardware-Token, CI-Secret). Auch `openssl genpkey -algorithm ed25519` erzeugt einen passenden Schlüssel.

## Signieren und prüfen {#signieren}

```
scripts/sign-catalog sign -key ~/.config/con10er/catalog.key -dir pfad/zum/katalog
scripts/sign-catalog verify -dir pfad/zum/katalog -pub ed25519:…
```

Statt `-key` geht auch die Umgebungsvariable `CON10ER_CATALOG_KEY` mit dem PEM-Text, etwa in einer CI. Nach jeder Änderung an einer Datei signierst du neu und committest `MANIFEST` und `MANIFEST.sig` mit.

## In CON10ER eintragen {#eintragen}

Für einen eigenen Katalog trägst du den öffentlichen Schlüssel unter **Apps › Kataloge** beim Katalog ein. Ab dann nimmt CON10ER ihn nur noch signiert an. Der offizielle Katalog wird mit dem Schlüssel des CON10ER-Projekts signiert; die öffentlichen Schlüssel dafür stehen im Code (`internal/appcatalog/keys.go`).
