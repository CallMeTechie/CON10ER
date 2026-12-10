---
title: Docker-TCP mit TLS
summary: Binde einen Docker-Host direkt über seine Docker-API an, ohne Agent. Die Verbindung läuft über TCP mit gegenseitigem TLS, meist auf Port 2376.
order: 40
runtimes: [docker]
related: [hosts/agent, hosts/podman, hosts/docker, hosts/labels]
open_in: /hosts/new?type=tcp
open_in_label: Host hinzufügen
keywords: [docker tcp, tls, 2376, ohne agent, dockerd, remote api, tlsverify, ca.pem, cert.pem, key.pem, zertifikat, client-zertifikat]
updated: 0.2.0
questions: Kann ich einen Docker-Host ohne Agent anbinden? | Warum schlägt der TLS-Handshake fehl?
---

Manche Server geben ihre Docker-API schon über TCP frei, abgesichert mit TLS. Solche Hosts kann CON10ER direkt ansprechen. Auf dem Host läuft dann kein Agent, CON10ER verbindet sich selbst mit dem Docker-Daemon.

Das ist praktisch für bestehende Server, auf denen du nichts Zusätzliches starten willst. Für neue Server empfehlen wir den [Agenten](hb:hosts/agent): Er braucht keinen offenen Port und kann mehr.

## Wann Docker-TCP passt {#wann}

- Der Host ist von CON10ER aus über das Netz erreichbar, zum Beispiel im selben LAN oder VPN.
- Docker läuft dort schon mit TLS auf Port 2376, oder du darfst den Daemon so einrichten.
- Du brauchst keine Host-Statistik und kein Host-Terminal.

> [!ACHTUNG]
> Gib die Docker-API nie ohne TLS frei. Wer sie erreicht, hat Root-Rechte auf dem Host. CON10ER verbindet sich deshalb nur mit gegenseitigem TLS: Der Daemon prüft das Zertifikat von CON10ER und CON10ER das des Daemons.

## Den Docker-Daemon vorbereiten {#daemon}

Der Daemon muss auf TCP lauschen und nur Clients mit einem Zertifikat seiner CA annehmen. Dafür brauchst du auf dem Host drei Dateien: das CA-Zertifikat `ca.pem`, das Server-Zertifikat `server-cert.pem` und den Server-Schlüssel `server-key.pem`.

```bash Terminal
dockerd -H unix:///var/run/docker.sock \
  -H tcp://0.0.0.0:2376 --tlsverify \
  --tlscacert=ca.pem \
  --tlscert=server-cert.pem \
  --tlskey=server-key.pem
```

Meist trägst du diese Optionen dauerhaft in `/etc/docker/daemon.json` oder in die systemd-Unit von Docker ein und startest Docker neu.

> [!HINWEIS]
> Das Server-Zertifikat muss den Namen oder die IP-Adresse enthalten, unter der CON10ER den Host erreicht (als Subject Alternative Name). Sonst lehnt CON10ER die Verbindung ab.

## Zertifikate für CON10ER {#zertifikate}

CON10ER meldet sich mit einem eigenen **Client-Zertifikat** beim Daemon an. Es muss von derselben CA signiert sein, der der Daemon vertraut (`--tlscacert`). Du brauchst also:

- `ca.pem`: die CA, die das Zertifikat des Daemons signiert hat.
- `cert.pem`: das Client-Zertifikat für CON10ER.
- `key.pem`: den passenden privaten Schlüssel.

Das sind dieselben Dateien, die auch der `docker`-Befehl mit `--tlsverify` auf deinem Rechner nutzt. CON10ER speichert sie verschlüsselt mit dem Server-Schlüssel (`CON10ER_SECRET_KEY`). Den privaten Schlüssel zeigt CON10ER danach nie wieder an.

## Host verbinden {#verbinden}

1. Öffne **Hosts** und klicke auf **Host hinzufügen**. [In CON10ER öffnen: Host hinzufügen](app:/hosts/new?type=tcp)
2. Wähle unter **1 · Verbindungsart** die Karte **Docker-TCP mit TLS**.
3. Trage bei **Host** den Namen oder die IP-Adresse ein, ohne `tcp://` und ohne Port, zum Beispiel `build-vm.example.de`.
4. Lass **Port** auf `2376`, wenn dein Daemon dort lauscht.
5. Füge den Inhalt von `ca.pem`, `cert.pem` und `key.pem` in die drei Felder ein.
6. Klicke auf **Verbindung testen**. CON10ER zeigt bei Erfolg „Verbunden“ mit Docker-Version, Anzahl der Container und Rechnernamen.
7. Trage rechts unter **3 · Name und Labels** einen Namen ein, optional Standort und Labels.
8. Klicke auf **Host hinzufügen**. Der Host erscheint sofort in der Liste.

Nach dem Test zeigt CON10ER unter den Feldern auch den Fingerprint der CA und wie lange das Client-Zertifikat gültig ist.

> [!TIPP]
> Auch beim Anlegen testet CON10ER die Verbindung noch einmal. Ein Host, der nicht antwortet, wird gar nicht erst gespeichert.

## Was ohne Agent geht {#funktionen}

- **Container, Images, Netzwerke, Volumes, Logs** und das Container-Terminal laufen über die Docker-API.
- **Stacks** laufen mit `docker compose`. CON10ER reicht Compose dafür einen privaten Socket, der über TLS weiterleitet.
- **Dateien und Backups** laufen über kurze Hilfscontainer auf dem Host. Die Hilfs-Images (Standard `busybox` und das restic-Image) müssen sich dort laden lassen.
- **Schwachstellen-Scans** starten einen Scanner-Container, der `/var/run/docker.sock` des Hosts einbindet.
- **Host-Statistik und Host-Terminal** gibt es nicht. Dafür braucht es den [Agenten](hb:hosts/agent).

## Zertifikate erneuern {#erneuern}

Zertifikate laufen irgendwann ab. So tauschst du sie aus:

1. Öffne **Hosts** und wähle beim Host **Bearbeiten**.
2. Klicke bei **Verbindung** auf **Ändern**.
3. Füge die neuen Zertifikate ein. Lässt du die Zertifikatsfelder leer, bleiben die gespeicherten.
4. Speichere. CON10ER testet die neue Verbindung vor dem Speichern.

Auch Host und Port änderst du hier, falls der Server umzieht.

## Wenn die Verbindung scheitert {#probleme}

Der Test nennt den Grund in Klartext. Die häufigsten:

- **Verbindung abgelehnt:** Docker lauscht nicht auf TCP oder eine Firewall blockt den Port. Prüfe, ob `dockerd` mit `-H tcp://0.0.0.0:2376 --tlsverify` läuft.
- **Kein TLS-Dienst:** Auf dem Port antwortet Docker ohne TLS oder ein anderer Dienst. `--tlsverify` fehlt.
- **Zertifikat nicht von der CA signiert:** `ca.pem` passt nicht zum Zertifikat des Daemons.
- **Zertifikat passt nicht zum Host:** Nutze genau den Namen oder die IP-Adresse aus dem Server-Zertifikat.
- **Client-Zertifikat abgelehnt:** `cert.pem` stammt von einer anderen CA als der, der der Daemon vertraut.
- **Zertifikat abgelaufen:** Neue Zertifikate erzeugen und wie oben beschrieben erneuern.
- **Zeitüberschreitung:** Adresse falsch oder eine Firewall verwirft die Pakete.

Ob die Zertifikate passen, prüfst du auch vom CON10ER-Server aus mit dem Docker-Client:

```bash Terminal
docker --tlsverify \
  --tlscacert=ca.pem --tlscert=cert.pem --tlskey=key.pem \
  -H tcp://build-vm.example.de:2376 version
```
