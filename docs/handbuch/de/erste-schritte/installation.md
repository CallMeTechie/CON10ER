---
title: CON10ER auf deinem Server installieren
summary: Installiere CON10ER mit Docker Compose auf einem Homeserver oder VPS. CON10ER verwaltet dann direkt den Docker dieses Servers.
order: 20
runtimes: [docker]
related: [erste-schritte/erste-anmeldung, betrieb/installation, betrieb/reverse-proxy, hosts/docker]
keywords: [installieren, setup, docker compose, homeserver, nas, vps, docker socket, setup-token]
updated: 0.2.0
questions: Wie installiere ich CON10ER auf meinem NAS? | Brauche ich eine Domain für CON10ER?
---

Der einfachste Weg: CON10ER läuft als Container auf deinem Server und verwaltet den Docker auf genau diesem Server über den **Docker-Socket**. Dieser Server erscheint nach der Installation von selbst als Host `local` („dieser Server“), du musst ihn nicht hinzufügen. Weitere Server bindest du später unter **Hosts → Host hinzufügen** an, siehe [Agent](hb:hosts/agent).

## Was du brauchst {#voraussetzungen}

- Einen Linux-Server mit **Docker Engine 24** oder neuer und dem Compose-Plugin (`docker compose`). Prozessoren mit `amd64` oder `arm64` werden unterstützt.
- Etwa 200 MB freien Speicher für CON10ER selbst.
- Für Passkeys und den Zugriff von außen später einen Domainnamen. Für den Anfang reicht die IP-Adresse im Heimnetz.

> [!ACHTUNG]
> Wer den Docker-Socket bedienen kann, hat Root-Rechte auf dem Server. Schütze CON10ER deshalb wie einen Root-Zugang: starke Passwörter, zweiter Faktor und nicht ungeschützt ins Internet stellen.

## Installation in vier Schritten {#schritte}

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

Alles, was CON10ER sich merkt, liegt im Volume `con10er_data` unter `/data`: die Datenbank `con10er.db`, der Hauptschlüssel `secret.key` und die interne Zertifizierungsstelle für Agenten. Sichere dieses Volume, siehe [CON10ER sichern](hb:betrieb/sicherung).

## Wenn etwas nicht klappt {#probleme}

- **Kein Setup-Token im Log:** Es gibt schon ein Benutzerkonto. Melde dich damit an.
- **„permission denied“ am Docker-Socket:** `DOCKER_GID` stimmt nicht. Prüfe sie mit `stat -c %g /var/run/docker.sock` und starte neu.
- **Seite nicht erreichbar:** Prüfe mit `docker ps`, ob der Container läuft und Port 8080 frei ist.
