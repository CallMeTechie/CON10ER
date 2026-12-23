---
title: CON10ER auf deinem Server installieren
summary: Installiere CON10ER mit einer Zeile oder von Hand mit Docker Compose auf einem Homeserver oder VPS. CON10ER verwaltet dann direkt den Docker dieses Servers.
order: 20
runtimes: [docker]
related: [erste-schritte/erste-anmeldung, betrieb/installation, betrieb/reverse-proxy, hosts/docker]
keywords: [installieren, setup, install.sh, installationsskript, einzeiler, curl, docker compose, homeserver, nas, vps, docker socket, setup-token, ssh-tunnel, con10er_bind, firewall]
updated: 0.11.0
questions: Wie installiere ich CON10ER auf meinem NAS? | Brauche ich eine Domain für CON10ER? | Was macht das Installationsskript? | Warum erreiche ich Port 8080 nach der Installation mit --edge nicht?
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

Das Skript fragt nach dem Port (Standard `8080`), einer optionalen Domain, ob die Ports 80 und 443 für [CON10ER Edge](hb:domains/edge) und das HTTPS des Servers freigegeben werden sollen und ob die Weboberfläche [nur auf dem Server selbst](#nur-lokal) erreichbar sein soll. Danach zeigt es, wie du die Weboberfläche erreichst, und das **Setup-Token** für deinen Admin.

> [!TIPP]
> Sieh dir ein Skript an, bevor du es mit root-Rechten ausführst: `curl -fsSLO https://con10er.com/install.sh`, dann `less install.sh` und `sh install.sh`. Dieselbe Datei hängt an jedem Release auf GitHub, ihre Prüfsumme steht im signierten `SHA256SUMS`.

Was das Skript macht:

- Es prüft Linux, root-Rechte (oder sudo bzw. die Gruppe `docker`), Docker und `docker compose`. Docker selbst installiert es nicht, sondern nennt dir die Anleitung.
- Es lädt `compose.yaml` der neuesten Version (oder der mit `--version` gewählten) von GitHub, nur über HTTPS, und bricht ab, wenn die Prüfsumme nicht zu `SHA256SUMS` des Releases passt.
- Es legt `/opt/con10er` an, die Daten liegen in `/opt/con10er/data`. In die `.env` schreibt es Version, Port und Adresse der Weboberfläche (`CON10ER_BIND`), Gruppe des Docker-Sockets und einen einmalig erzeugten **Hauptschlüssel** (`CON10ER_SECRET_KEY`), Rechte `600`. Eine bestehende `.env` und vorhandene Daten überschreibt es nie.
- Es startet CON10ER mit `docker compose pull` und `docker compose up -d` und wartet, bis der Server gesund ist.

Ohne Rückfragen, etwa für eine Automatisierung, übergibst du die Antworten als Optionen:

```bash Terminal
curl -fsSL https://con10er.com/install.sh | sh -s -- --yes --port 8443 --domain con10er.example.com
```

| Option | Bedeutung |
|---|---|
| `--dir PFAD` | Installationsverzeichnis, Standard `/opt/con10er` |
| `--port PORT` | Port der Weboberfläche, Standard `8080` |
| `--bind ADRESSE` | Adresse, auf der der Server den Port der Weboberfläche veröffentlicht, z. B. `127.0.0.1`, `192.168.1.10` oder `::1`; `all` für alle Adressen. Standard: alle Adressen, mit `--domain` oder `--edge` nur `127.0.0.1`, siehe [unten](#nur-lokal) |
| `--local` | Kurz für `--bind 127.0.0.1`: Weboberfläche nur auf dem Server selbst, Zugriff per SSH-Tunnel |
| `--domain NAME` | Domain, unter der CON10ER später per HTTPS erreichbar ist |
| `--edge` | Ports 80 und 443 für CON10ER Edge und das HTTPS des Servers veröffentlichen, siehe [unten](#edge); sind sie belegt, warnt das Skript und lässt sie weg |
| `--ipv6`, `--no-ipv6` | CON10ER zusätzlich an ein eigenes Docker-Netz mit IPv6 hängen oder nicht, damit es die echten Adressen von IPv6-Besuchern sieht. Bei einer neuen Installation Standard, wenn Docker es kann (ab Version 28), bei einer bestehenden nur auf Wunsch, siehe [IPv6](hb:domains/edge#ipv6) |
| `--version vX.Y.Z` | Diese Version statt der neuesten |
| `--update` | Bestehende Installation aktualisieren |
| `--yes` | Ohne Rückfragen |

Führst du das Skript erneut aus, erkennt es die Installation, zeigt installierte und neue Version und aktualisiert erst nach deiner Bestätigung (oder mit `--yes`). Daten und `.env` bleiben, ein Downgrade lehnt es ab. `--bind` und `--local` wirken auch auf eine bestehende Installation; sonst ändert ein Update nichts daran, wo die Weboberfläche erreichbar ist.

> [!ACHTUNG]
> Die `.env` enthält den Hauptschlüssel. Ohne ihn sind gesicherte Daten unbrauchbar: Sichere sie zusammen mit dem Datenverzeichnis, siehe [CON10ER sichern](hb:betrieb/sicherung).

## Mit CON10ER Edge auf 80 und 443 {#edge}

Soll alles direkt auf diesem Server ankommen, installierst du mit `--edge` und deiner Domain:

```bash Terminal
curl -fsSL https://con10er.com/install.sh | sh -s -- --yes --domain con10er.example.com --edge
```

Das Skript legt neben `compose.yaml` die Datei `compose.edge.yaml` an. Darin lauscht [CON10ER Edge](hb:domains/edge) im Container auf den Ports 80 und 443, und der Server veröffentlicht seine Ports 80 und 443 dorthin. Der Container läuft weiter als normaler Benutzer ohne zusätzliche Rechte; Ports unter 1024 erlaubt Docker im Netz des Containers ohnehin.

Direkt nach der Installation lauscht CON10ER nur auf Port 8080 und spricht dort unverschlüsselt HTTP. Die Ports 80 und 443 sind zwar veröffentlicht, antworten aber erst, wenn du HTTPS in der Weboberfläche einschaltest. Damit dein Passwort bis dahin nicht im Klartext durchs Internet geht, veröffentlicht das Skript Port 8080 mit `--edge` oder `--domain` nur auf `127.0.0.1`; du erreichst ihn über einen SSH-Tunnel, siehe [Nur auf dem Server erreichbar](#nur-lokal).

Danach in vier Schritten zu HTTPS über deine Domain:

1. Lass die Domain per A- bzw. AAAA-Eintrag auf den Server zeigen und gib die Ports 80 und 443 in der Firewall frei.
2. Öffne auf deinem Rechner den SSH-Tunnel, den das Skript am Ende anzeigt (`ssh -L 8080:127.0.0.1:8080 <benutzer>@<server>`), öffne `http://localhost:8080` und lege mit dem Setup-Token deinen Admin an.
3. Schalte unter **Einstellungen › Server › Zertifikate & Zugang** HTTPS mit Let’s Encrypt für deine Domain ein. Der HTTPS-Port ist mit `443` schon vorbelegt.
4. Stell unter **Domains › Eingang** den Eingang auf **CON10ER Edge**, damit Edge auch die Routen deiner Projekte bedient.

Ab dann erreichst du CON10ER unter `https://con10er.example.com`. Das HTTPS des Servers und Edge teilen sich die Ports: Edge beantwortet die Hostnamen der Routen deiner Projekte, deine Domain und die IP-Adresse gehen an CON10ER selbst. Andere Namen zeigen eine neutrale Seite, siehe [Unbekannte Namen](hb:domains/edge#unbekannte-namen). Anfragen an Port 8080 leitet CON10ER dann auf HTTPS weiter.

> [!HINWEIS]
> Andere Host-Ports wählst du vor der Installation mit den Variablen `CON10ER_EDGE_HTTP_PORT` und `CON10ER_EDGE_HTTPS_PORT`; das Skript schreibt sie in die `.env`. Let’s Encrypt prüft aber immer über Port 80 von außen.

## Nur auf dem Server erreichbar {#nur-lokal}

Docker veröffentlicht Ports an der Firewall des Hosts vorbei: Eine Regel in `ufw` oder `firewalld` schützt Port 8080 nicht. Wo der Port erreichbar ist, bestimmt deshalb die Variable `CON10ER_BIND` in der `.env`:

| `CON10ER_BIND` | Weboberfläche erreichbar |
|---|---|
| leer | auf allen Adressen des Servers (IPv4 und IPv6), Standard ohne Domain und ohne Edge, etwa im Heimnetz |
| `127.0.0.1` | nur auf dem Server selbst, Standard mit `--domain` oder `--edge` |
| `192.168.1.10` | nur auf dieser Adresse, etwa der im Heimnetz |

Mit `127.0.0.1` kommst du von deinem Rechner aus über einen SSH-Tunnel an die Weboberfläche:

```bash Terminal
ssh -L 8080:127.0.0.1:8080 <benutzer>@<server>
```

Solange der Tunnel offen ist, erreichst du CON10ER im Browser unter `http://localhost:8080`. Ist HTTPS eingeschaltet, nutzt du `https://<domain>`.

Eine bestehende Installation stellst du mit dem Skript um, Daten und übrige `.env` bleiben unverändert:

```bash Terminal
curl -fsSL https://con10er.com/install.sh | sh -s -- --update --local
```

Mit `--bind all` veröffentlichst du die Weboberfläche wieder auf allen Adressen. Läuft eine Installation mit Edge auf allen Adressen, warnt das Skript bei jedem Aufruf und nennt diesen Befehl.

> [!HINWEIS]
> Hast du die Adresse früher von Hand in den Port geschrieben (`CON10ER_PORT=127.0.0.1:8080`), teilt das Skript das beim nächsten Update in `CON10ER_BIND=127.0.0.1` und `CON10ER_PORT=8080` auf. Die Weboberfläche bleibt dabei auf derselben Adresse.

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
- **Seite nicht erreichbar:** Prüfe mit `docker ps`, ob der Container läuft und Port 8080 frei ist. Mit `--domain` oder `--edge` ist Port 8080 nur auf dem Server selbst erreichbar; öffne den [SSH-Tunnel](#nur-lokal).
- **Skript meldet „Port(s) 80 443 sind belegt“:** Ein anderer Webserver oder Reverse-Proxy nutzt die Ports. Das Skript installiert ohne Edge; gib die Ports frei und installiere neu oder richte Edge später ein.
- **`https://<domain>` antwortet nicht:** Prüfe, ob der Eingang unter **Domains › Eingang** auf CON10ER Edge steht, HTTPS unter **Einstellungen › Server › Zertifikate & Zugang** mit Port `443` eingeschaltet ist und die Domain auf den Server zeigt.
