---
title: CON10ER auf deinem Server installieren
summary: Installiere CON10ER mit einer Zeile oder von Hand mit Docker Compose auf einem Homeserver oder VPS. CON10ER verwaltet dann direkt den Docker dieses Servers.
order: 20
runtimes: [docker]
related: [erste-schritte/erste-anmeldung, betrieb/installation, betrieb/reverse-proxy, hosts/docker]
keywords: [installieren, setup, install.sh, installationsskript, einzeiler, curl, docker compose, homeserver, nas, vps, docker socket, setup-token]
updated: 0.4.0
questions: Wie installiere ich CON10ER auf meinem NAS? | Brauche ich eine Domain für CON10ER? | Was macht das Installationsskript?
---

Der einfachste Weg: CON10ER läuft als Container auf deinem Server und verwaltet den Docker auf genau diesem Server über den **Docker-Socket**. Dieser Server erscheint nach der Installation von selbst als Host `local` („dieser Server“), du musst ihn nicht hinzufügen. Weitere Server bindest du später unter **Hosts → Host hinzufügen** an, siehe [Agent](hb:hosts/agent).

## Was du brauchst {#voraussetzungen}

- Einen Linux-Server mit **Docker Engine 24** oder neuer und dem Compose-Plugin (`docker compose`). Prozessoren mit `amd64` oder `arm64` werden unterstützt.
- Etwa 200 MB freien Speicher für CON10ER selbst.
- Für Passkeys und den Zugriff von außen später einen Domainnamen. Für den Anfang reicht die IP-Adresse im Heimnetz.

> [!ACHTUNG]
> Wer den Docker-Socket bedienen kann, hat Root-Rechte auf dem Server. Schütze CON10ER deshalb wie einen Root-Zugang: starke Passwörter, zweiter Faktor und nicht ungeschützt ins Internet stellen.

## Installation in einer Zeile {#skript}

Auf einem Linux-Server mit Docker genügt eine Zeile:

```bash Terminal
curl -fsSL https://con10er.com/install.sh | sh
```

Das Skript fragt nach dem Port (Standard `8080`), einer optionalen Domain und ob die Ports 80 und 443 für HTTPS freigegeben werden sollen. Danach zeigt es die Adresse der Weboberfläche und das **Setup-Token** für deinen Admin.

> [!TIPP]
> Sieh dir ein Skript an, bevor du es mit root-Rechten ausführst: `curl -fsSLO https://con10er.com/install.sh`, dann `less install.sh` und `sh install.sh`. Dieselbe Datei hängt an jedem Release auf GitHub, ihre Prüfsumme steht im signierten `SHA256SUMS`.

Was das Skript macht:

- Es prüft Linux, root-Rechte (oder sudo bzw. die Gruppe `docker`), Docker und `docker compose`. Docker selbst installiert es nicht, sondern nennt dir die Anleitung.
- Es lädt `compose.yaml` der neuesten Version (oder der mit `--version` gewählten) von GitHub, nur über HTTPS, und bricht ab, wenn die Prüfsumme nicht zu `SHA256SUMS` des Releases passt.
- Es legt `/opt/con10er` an, die Daten liegen in `/opt/con10er/data`. In die `.env` schreibt es Version, Port, Gruppe des Docker-Sockets und einen einmalig erzeugten **Hauptschlüssel** (`CON10ER_SECRET_KEY`), Rechte `600`. Eine bestehende `.env` und vorhandene Daten überschreibt es nie.
- Es startet CON10ER mit `docker compose pull` und `docker compose up -d` und wartet, bis der Server gesund ist.

Ohne Rückfragen, etwa für eine Automatisierung, übergibst du die Antworten als Optionen:

```bash Terminal
curl -fsSL https://con10er.com/install.sh | sh -s -- --yes --port 8443 --domain con10er.example.com
```

| Option | Bedeutung |
|---|---|
| `--dir PFAD` | Installationsverzeichnis, Standard `/opt/con10er` |
| `--port PORT` | Port der Weboberfläche, Standard `8080` |
| `--domain NAME` | Domain, unter der CON10ER später per HTTPS erreichbar ist |
| `--edge` | Ports 80 und 443 für HTTPS im Server bzw. CON10ER Edge veröffentlichen; sind sie belegt, warnt das Skript und lässt sie weg |
| `--version vX.Y.Z` | Diese Version statt der neuesten |
| `--update` | Bestehende Installation aktualisieren |
| `--yes` | Ohne Rückfragen |

Führst du das Skript erneut aus, erkennt es die Installation, zeigt installierte und neue Version und aktualisiert erst nach deiner Bestätigung (oder mit `--yes`). Daten und `.env` bleiben, ein Downgrade lehnt es ab.

> [!ACHTUNG]
> Die `.env` enthält den Hauptschlüssel. Ohne ihn sind gesicherte Daten unbrauchbar: Sichere sie zusammen mit dem Datenverzeichnis, siehe [CON10ER sichern](hb:betrieb/sicherung).

## Von Hand mit Docker Compose {#schritte}

Lieber ohne Skript? Dann in vier Schritten:

1. Lege ein Verzeichnis an und lade die Compose-Datei herunter.
2. Schreibe die Gruppen-ID des Docker-Sockets und die Version in die Datei `.env`.
3. Starte CON10ER mit `docker compose up -d`.
4. Hol dir das **Setup-Token** aus dem Log und öffne `http://<server>:8080` im Browser.

```bash Terminal
mkdir -p /opt/con10er && cd /opt/con10er
curl -fsSLO https://raw.githubusercontent.com/CallMeTechie/CON10ER/main/deploy/docker-compose.yml
echo "DOCKER_GID=$(stat -c %g /var/run/docker.sock)" > .env
docker compose up -d
docker logs con10er 2>&1 | grep setup_token
```

Die Compose-Datei startet CON10ER als normalen Benutzer mit schreibgeschütztem Dateisystem. Den Socket erreicht der Container über die Gruppe des Sockets (`DOCKER_GID`), nicht als root.

> [!TIPP]
> Setz für den Produktivbetrieb eine feste Version, zum Beispiel `CON10ER_VERSION=0.2.0` in der `.env`. Dann aktualisierst du bewusst und nicht aus Versehen.

## Wo deine Daten liegen {#daten}

Alles, was CON10ER sich merkt, liegt unter `/data` im Container: mit dem Installationsskript im Verzeichnis `/opt/con10er/data`, bei der Installation von Hand im Volume `con10er_data`. Dort liegen die Datenbank `con10er.db`, der Hauptschlüssel `secret.key` (beim Skript stattdessen in der `.env`) und die interne Zertifizierungsstelle für Agenten. Sichere Daten und `.env`, siehe [CON10ER sichern](hb:betrieb/sicherung).

## Wenn etwas nicht klappt {#probleme}

- **Kein Setup-Token im Log:** Es gibt schon ein Benutzerkonto. Melde dich damit an.
- **„permission denied“ am Docker-Socket:** `DOCKER_GID` stimmt nicht. Prüfe sie mit `stat -c %g /var/run/docker.sock` und starte neu.
- **Skript meldet „Prüfsumme stimmt nicht“:** Die geladene Datei ist nicht die des Releases. Das Skript hat nichts geändert; versuche es später erneut oder installiere von Hand.
- **Skript meldet „compose.yaml konnte nicht geladen werden“:** Ältere Releases liefern die Datei nicht mit. Wähle mit `--version` eine neuere Version oder installiere von Hand.
- **Seite nicht erreichbar:** Prüfe mit `docker ps`, ob der Container läuft und Port 8080 frei ist.
