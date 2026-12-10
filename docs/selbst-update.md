# Selbst-Update

CON10ER aktualisiert sich und seine Agenten auf Wunsch selbst: **Einstellungen → Updates** (Recht `system:update`, hat
nur die Rolle Administrator). Jede Aktion steht im Audit-Log (`update.check`, `update.settings`, `update.server`,
`update.agent`), jeder Lauf im Verlauf der Seite.

## Prüfung

- Quelle sind die GitHub-Releases von `CallMeTechie/CON10ER`. Kanal **Stabil** berücksichtigt nur Releases ohne
  Vorabkennung, **Vorabversionen** auch `-rc.N` und ähnliche.
- Automatisch täglich um 04:00 (Serverzeit) und kurz nach dem Start, wenn die letzte Prüfung älter als ein Tag ist;
  jederzeit mit „Jetzt prüfen“. `CON10ER_UPDATE_CHECK=false` schaltet die Prüfung ganz ab.
- Gibt es eine neuere Version, zeigt die Seite einen Auszug aus `CHANGELOG.md` dieses Tags, und die Signatur wird
  sofort geprüft. Bei „Bei neuer Version benachrichtigen“ gibt es einen Punkt an „Einstellungen“ in der Seitenleiste
  und das Ereignis `system.update_available` für Benachrichtigungsregeln (einmal je Version). „Später“ blendet den
  Hinweis im Browser bis zur nächsten Version aus.

## Signaturprüfung

Installiert wird nur, was der Release-Workflow keylos mit cosign signiert hat:

| | |
|---|---|
| Identität | `https://github.com/CallMeTechie/CON10ER/.github/workflows/release.yml@refs/tags/v<Version>` |
| Aussteller | `https://token.actions.githubusercontent.com` |
| Vertrauensanker | öffentliche Sigstore-Instanz (Fulcio, Rekor, CT-Log), per TUF geladen und unter `<DATA_DIR>/sigstore` zwischengespeichert |

- **Container:** Der Tag `<Image>:<Version>` wird zum Digest aufgelöst; an diesem Digest muss ein Sigstore-Bundle
  (OCI-Referrer, bei ghcr.io über den Tag `sha256-<digest>`) mit der cosign-Signatur (`https://sigstore.dev/cosign/sign/v1`)
  hängen. Geladen und gestartet wird danach genau dieser Digest (`<Image>@sha256:…`).
- **Binary:** Das Bundle von `SHA256SUMS` und das Bundle des Binarys müssen gültig sein, und die Prüfsumme des Binarys
  muss in `SHA256SUMS` stehen.
- Die Prüfung läuft in Go mit sigstore-go; ein cosign-Programm wird nicht gebraucht. Releases ab 0.1.1 tragen
  Sigstore-Bundles (cosign 3). Die Signaturen von 0.1.0 (cosign 2, altes Format) erkennt sie nicht – ein Update auf
  0.1.0 ist ohnehin nie nötig.
- Schlägt die Prüfung fehl, bleibt „Jetzt aktualisieren“ gesperrt. Abschalten lässt sie sich nur in Test-Builds
  (Build-Tag `con10er_insecure_update`, siehe `scripts/e2e-selfupdate.sh`); Release-Builds setzen dieses Tag nie.

## Installationsarten

Die Seite zeigt die erkannte Art:

- **Container:** `/.dockerenv` bzw. `/run/.containerenv` vorhanden und der eigene Container ist über den lokalen
  Docker-Host (eingebundener Socket) zu finden – über den Hostnamen oder, bei `network_mode: host`, über die
  Container-ID aus der Mount-Tabelle.
- **systemd:** `INVOCATION_ID` gesetzt; **Binary:** sonst.

### Container

1. Optional Backup der CON10ER-Datenbank (Backup-Richtlinien mit der Quelle „CON10ER-Datenbank“ und „Vor Updates“;
   ohne solche Richtlinie ist das Kästchen gesperrt). Schlägt das Backup fehl, wird nicht aktualisiert.
2. Signatur prüfen, Image per Digest laden.
3. Einen kurzlebigen Hilfscontainer aus dem **neuen** Image starten (`con10er-server update-helper`, gleicher Benutzer
   und gleiche Gruppen, nur der Docker-Socket eingebunden, ohne Netz, schreibgeschütztes Dateisystem).
4. Der Hilfscontainer wartet kurz, benennt den alten Container um (`<name>-c10old-<zeit>`), stoppt ihn und legt den
   neuen mit **gleicher Konfiguration** an: Name, Umgebung, Mounts und Volumes (auch anonyme), Ports, Netzwerke mit
   Aliasen, Neustart-Richtlinie, Labels (auch die von Compose), Benutzer, Capabilities.
5. Er wartet, bis der neue Container `healthy` ist (ohne Healthcheck: 15 s ohne Absturz), höchstens 3 Minuten. Dann
   entfernt er den alten Container. Sonst entfernt er den neuen, benennt den alten zurück und startet ihn wieder
   (**Zurückrollen**).
6. Der gestartete Server trägt das Ergebnis in den Verlauf ein (erfolgreich bzw. zurückgerollt mit der Meldung des
   Hilfscontainers) und räumt den Hilfscontainer weg.

Dauer: etwa 30 Sekunden plus Ladezeit des Images. Die Oberfläche lädt sich nach dem Neustart selbst neu.

Mit Docker Compose bleibt der Container danach kompatibel (gleicher Name und gleiche Labels). Damit ein späteres
`docker compose up` nicht wieder die alte Version startet, im Compose-File die Version anpassen
(`CON10ER_VERSION`).

### Binary und systemd

1. Optional Backup wie oben.
2. `con10er-server_<version>_linux_<arch>`, das Signatur-Bundle, `SHA256SUMS` und dessen Bundle laden und prüfen.
3. Das Binary daneben schreiben und atomar über das laufende umbenennen; das alte bleibt als `<pfad>.old`.
4. Server beenden (wie bei SIGTERM) und sich selbst mit `exec` neu starten – gleiche PID, systemd und andere
   Supervisoren merken davon nichts.

Das Verzeichnis des Binarys muss für den Dienstbenutzer beschreibbar sein, sonst zeigt die Seite den Grund an
(z. B. bei `/usr/local/bin` als root-Eigentum: von Hand aktualisieren oder das Binary in ein eigenes Verzeichnis legen).

## Agenten

- Ziel ist immer die Version des Servers (Agent-Image `CON10ER_AGENT_IMAGE` ohne Tag, Standard
  `ghcr.io/callmetechie/con10er-agent`). Hosts ohne Agent (lokaler Socket) erscheinen nicht.
- „Aktualisieren“ bzw. „Alle Agenten aktualisieren“: Der Server prüft die Signatur des Agent-Images und schickt dem
  Agenten durch den Tunnel den Auftrag mit dem geprüften Digest. Der Agent nimmt nur Images seines eigenen
  Repositorys per Digest an, lädt es und ersetzt seinen Container mit einem Hilfscontainer wie oben (mit
  Zurückrollen). Erfolgreich ist das Update, wenn sich der Agent mit der neuen Version zurückmeldet (höchstens
  5 Minuten).
- Offline-Agenten werden vorgemerkt und aktualisiert, sobald sie sich verbinden.
- Agenten vor 0.2.0 kennen den Auftrag nicht und Agenten ohne Container (Binary) können sich nicht selbst ersetzen; die
  Seite meldet das, sie werden wie bisher von Hand aktualisiert ([Upgrade](upgrade.md)).

## Tests

- `go test ./internal/selfupdate/` – gefälschte GitHub-API, gefälschte Signaturen und eine virtuelle Sigstore-Instanz
  (falsche Identität, falscher Tag, fremde CA, manipulierte Prüfsumme, Provenienz statt Signatur).
- `CON10ER_TEST_REAL_SIGSTORE=1 go test -run TestRealSigstoreBundle ./internal/selfupdate/` – prüft ein echtes Bundle
  des Release-Workflows von ghcr.io gegen die echte Sigstore-Instanz.
- `scripts/e2e-selfupdate.sh` – Ende-zu-Ende mit dem lokalen Docker: drei lokal gebaute Test-Images (Test-Build ohne
  Signaturprüfung), lokale Registry, gefälschte Release-Liste; prüft Update mit gleicher Konfiguration und Daten
  sowie das Zurückrollen bei einem kaputten Release.
