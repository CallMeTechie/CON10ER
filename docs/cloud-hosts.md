# Hosts für CON10ER Cloud vorbereiten

Diese Anleitung ist für Betreiber von [CON10ER Cloud](handbuch/de/betrieb/cloud-kunden.md): Auf **Cloud-Hosts** laufen
die Stacks deiner Kunden nebeneinander. Du bindest einen eigenen Linux-Host wie gewohnt über den Agent an und nimmst ihn
danach in die CON10ER Cloud auf. Kunden sehen diese Hosts nie. Sie sehen nur „CON10ER Cloud“.

Kunden dürfen beliebige Images starten. Behandle jeden Container deshalb als fremd und möglicherweise feindlich. Der
Docker-Filter von CON10ER verhindert privilegierte Container, Host-Pfade, Host-Ports und den Zugriff auf andere Kunden. Den
Rest – Kernel, Netz und Speicherplatz – musst du auf dem Host selbst absichern.

## Der kurze Weg: ein Befehl

Du brauchst einen **leeren** Server mit Debian oder Ubuntu (x86_64 oder arm64), mindestens 20 GB freiem Speicherplatz und
root-Zugang. Andere Systeme mit systemd gehen auch, wenn Docker schon installiert ist.

1. Öffne in CON10ER **Einstellungen › Server › Cloud-Hosts › Neuen Cloud-Host einrichten**, gib dem Server einen Namen und
   klicke auf **Befehl erzeugen**.
2. Führe den Befehl auf dem neuen Server als root aus. Er sieht so aus:

   ```bash
   { echo CON10ER_ENROLL_TOKEN=c10e_…
     curl -fsSL https://github.com/CallMeTechie/CON10ER/releases/download/v<Version>/cloud-host.sh
   } | sh -s -- --server https://con10er.example.com \
     --fingerprint <CA-Fingerprint> \
     --image ghcr.io/callmetechie/con10er-agent:<Version>
   ```

   Das Skript prüft den Server, zeigt, was es ändern will, und fragt nach. Das Token gilt 15 Minuten und einmal. Es steht nicht
   in der Prozessliste und erscheint in keiner Ausgabe.
3. Sobald der Server verbunden ist, prüft CON10ER ihn. Mit **Host hinzufügen** nimmst du ihn auf.

Das Skript macht die Schritte 1 bis 4 dieser Anleitung:

| Was | Wo |
|---|---|
| Docker aus der Paketquelle von Docker, falls es fehlt (nur Debian und Ubuntu) | `/etc/apt/sources.list.d/docker.list`, `/etc/apt/keyrings/docker.asc` |
| gVisor mit geprüfter Prüfsumme | `/usr/local/lib/con10er-gvisor`, `/usr/local/bin/runsc` |
| Einstellungen für Docker; Vorhandenes bleibt, die alte Datei wird gesichert | `/etc/docker/daemon.json` |
| Firewall für Container, auch nach einem Neustart | `/usr/local/sbin/con10er-cloud-firewall`, `con10er-cloud-firewall.service` |
| Kein Weg für den Docker-Dienst in interne Netze | `/etc/systemd/system/docker.service.d/con10er-cloud.conf` |
| Agent im Netz des Hosts | Container und Volume `con10er-agent` |

Die Firewall gilt nur für die Netze von Docker. Dein Zugang per SSH bleibt, wie er ist.

**Es bricht ab, bevor es etwas ändert**, wenn der Server ungeeignet ist: CON10ER selbst, andere Container oder Volumes laufen
dort, Docker ist über das Netz erreichbar oder Teil eines Swarm, der DNS-Server liegt in einem internen Netz, oder
`daemon.json` widerspricht den Regeln. Es nennt alle Punkte auf einmal.

Ein zweiter Lauf ändert nur, was fehlt. Nützliche Optionen (alle zeigt `--help`):

| Option | Wirkung |
|---|---|
| `--check` | nur prüfen, nichts einrichten; auch später auf einem laufenden Cloud-Host |
| `--yes` | ohne Rückfrage |
| `--allow 10.0.0.2` | diese interne Adresse darf der Docker-Dienst erreichen, etwa einen DNS-Server; mehrfach möglich |
| `--pool 10.64.0.0/14` | anderer Adressbereich für die Netze der Kunden |
| `--swap 8` | Auslagerungsdatei mit 8 GB, falls es noch keinen Swap gibt |
| `--update-gvisor` | neueste Version von gVisor; laufende Container behalten ihre, bis sie neu starten |

Der Rest dieser Anleitung erklärt die Schritte und zeigt sie von Hand.

## Kurzfassung von Hand

1. Eigener Host nur für diesen Zweck: Linux, Docker 24 oder neuer, kein Swarm, keine anderen Dienste, keine Zugangsdaten.
2. gVisor (`runsc`) installieren, ersatzweise `userns-remap` einschalten.
3. Adressbereiche mit /24-Netzen, öffentliche DNS-Server und Log-Größe in `/etc/docker/daemon.json` setzen.
4. Firewall für Container setzen: Metadaten-Adresse, private Netze, den Host selbst und Port 25 sperren.
5. Agent im Host-Netz starten.
6. Host in CON10ER aufnehmen. CON10ER prüft vorher, was es von außen prüfen kann, und nennt jeden Mangel.

Der Server, auf dem CON10ER selbst läuft, wird nie ein Cloud-Host.

## 1. Kunden vom Host trennen

CON10ER nimmt einen Host nur auf, wenn eine der beiden Trennungen aktiv ist. Findet es `runsc`, startet es **jeden**
Kunden-Container damit; eine andere Runtime lässt der Filter nicht zu.

| | gVisor (`runsc`) – empfohlen | `userns-remap` |
|---|---|---|
| Schutz | Container sprechen mit einem eigenen Kernel im Benutzerbereich. Lücken im Linux-Kernel treffen den Host viel seltener. | root im Container ist auf dem Host ein Benutzer ohne Rechte. Der Kernel bleibt gemeinsam. |
| Nachteil | Etwas langsamer bei vielen Dateizugriffen; einzelne Programme laufen nicht | Alle Container des Hosts teilen sich denselben Benutzerbereich. Halte den Kernel besonders aktuell. |

**gVisor:** Installiere `runsc` nach der [Anleitung von gVisor](https://gvisor.dev/docs/user_guide/install/) und trage es in
`/etc/docker/daemon.json` ein (nächster Abschnitt). gVisor braucht Linux 5.9 oder neuer. Zum Paket gehören mehrere Dateien
(`runsc`, `containerd-shim-runsc-v1` und der Ordner `gvisor-bin`); sie müssen zusammen in einem Verzeichnis liegen. Prüfe danach:

```bash
docker run --rm --runtime runsc alpine:3.22 cat /proc/version   # nennt gVisor
```

**userns-remap:** Trage stattdessen `"userns-remap": "default"` ein. Docker legt dabei ein neues Datenverzeichnis an:
Vorhandene Images, Container und Volumes sind danach nicht mehr zu sehen. Stelle deshalb nur einen leeren Host um.

Beides zusammen geht auch; CON10ER benutzt dann `runsc`.

## 2. Docker einstellen

`/etc/docker/daemon.json` für einen neuen Host mit gVisor:

```json
{
  "runtimes": { "runsc": { "path": "/usr/local/bin/runsc" } },
  "default-address-pools": [{ "base": "10.200.0.0/14", "size": 24 }],
  "dns": ["9.9.9.9", "1.1.1.1"],
  "log-driver": "json-file",
  "log-opts": { "max-size": "10m", "max-file": "3" },
  "live-restore": true
}
```

- **`default-address-pools`**: Ohne diese Zeile reicht Docker nur für etwa 30 Netze. Jeder Stack braucht mindestens eins,
  der 31. schlüge also fehl. Das Beispiel reicht für 1024 Netze. Wähle einen Bereich, der bei dir frei ist.
- **`dns`**: Mit einem DNS-Server in deinem internen Netz verlören Container durch die Firewall unten die Namensauflösung.
- **`log-opts`**: Ohne Grenze füllt ein einziger gesprächiger Container die Platte.
- Schalte den Zugang zu Docker über das Netz (Port 2375/2376) nicht ein. CON10ER nimmt den Host sonst nicht auf.

Übernimm die Änderungen mit `systemctl restart docker`.

## 3. Firewall

Docker leitet Container-Verkehr an den üblichen Regeln von `ufw` und `firewalld` vorbei. Zwei Ketten zählen:

- **`DOCKER-USER`**: Verkehr von Containern **nach außen**,
- **`INPUT`**: Verkehr von Containern **zum Host selbst**.

Die folgenden Regeln gelten für alle Docker-Bridges (`docker0` und `br-…`). Verkehr zwischen Containern desselben Stacks
bleibt erlaubt, zwischen verschiedenen Netzen trennt Docker selbst.

```bash
#!/bin/sh
# /usr/local/sbin/con10er-cloud-firewall
set -eu
OUT=$(ip -4 route show default | awk '{print $5; exit}')   # Netzkarte ins Internet

iptables -N C10-CLOUD 2>/dev/null || iptables -F C10-CLOUD
iptables -A C10-CLOUD -m conntrack --ctstate ESTABLISHED,RELATED -j RETURN
# Metadaten des Anbieters (Zugangsdaten!)
iptables -A C10-CLOUD -d 169.254.0.0/16 -j DROP
# private Netze, auch auf derselben Netzkarte
for n in 10.0.0.0/8 172.16.0.0/12 192.168.0.0/16 100.64.0.0/10; do
  iptables -A C10-CLOUD -o "$OUT" -d "$n" -j DROP
done
# kein Mailversand (Spam); 465 und 587 mit Anmeldung bleiben offen
iptables -A C10-CLOUD -o "$OUT" -p tcp --dport 25 -j REJECT
iptables -A C10-CLOUD -j RETURN

iptables -N C10-HOST 2>/dev/null || iptables -F C10-HOST
iptables -A C10-HOST -m conntrack --ctstate ESTABLISHED,RELATED -j RETURN
iptables -A C10-HOST -j DROP

for i in docker0 br-+; do
  iptables -C DOCKER-USER -i "$i" -j C10-CLOUD 2>/dev/null || iptables -I DOCKER-USER -i "$i" -j C10-CLOUD
  iptables -C INPUT -i "$i" -j C10-HOST 2>/dev/null || iptables -I INPUT -i "$i" -j C10-HOST
done
```

Hat der Host weitere Netzkarten, etwa in ein internes Netz, sperre sie für Container ganz:
`iptables -I DOCKER-USER -i br-+ -o <Netzkarte> -j DROP`, ebenso für `docker0`.

Die Regeln überleben keinen Neustart. Führe das Skript mit einer systemd-Unit nach Docker aus:

```ini
# /etc/systemd/system/con10er-cloud-firewall.service
[Unit]
After=docker.service
Requires=docker.service
PartOf=docker.service

[Service]
Type=oneshot
RemainAfterExit=yes
ExecStart=/usr/local/sbin/con10er-cloud-firewall

[Install]
WantedBy=multi-user.target docker.service
```

Beim Start des Hosts laufen Container so einen Moment lang ohne Regeln. Das Skript vom kurzen Weg setzt sie deshalb zusätzlich
vor dem Start von Docker (`ExecStartPre=-/usr/local/sbin/con10er-cloud-firewall` in der Unit von Docker); dafür muss es die
Kette `DOCKER-USER` selbst anlegen.

Hast du IPv6 für Docker eingeschaltet, brauchst du dieselben Regeln mit `ip6tables` (private Netze: `fc00::/7`,
`fe80::/10`). Ohne diese Einstellung haben Container kein IPv6.

### IPv6 im Kernel und Zeitserver

Beides ist keine Pflicht, sonst scheitern aber einzelne Apps beim Start:

- **IPv6 im Kernel:** BookStack und Paperless-ngx öffnen auch einen IPv6-Port (`[::]`). Fehlt IPv6 im Kernel ganz, brechen
  sie ab. Eine IPv6-Adresse nach außen ist nicht nötig. Prüfe den Host mit `test -e /proc/net/if_inet6 && echo ok`. Kommt
  nichts, entferne `ipv6.disable=1` aus den Startoptionen des Kernels und starte den Host neu.
- **Zeitserver:** Joplin fragt beim Start `pool.ntp.org`. Die Regeln oben lassen das zu. Sperrt eine Firewall davor
  ausgehenden Verkehr, erlaube **UDP 123** nach außen. Halte auch die Uhr des Hosts selbst mit `chrony` oder
  `systemd-timesyncd` genau, Container übernehmen sie.

### Verbindungen des Docker-Dienstes

Images lädt nicht der Container, sondern der Docker-Dienst. Ein Kunde kann ihn mit einer Image-Adresse wie
`10.0.0.5:5000/x` in dein internes Netz schicken; die Regeln oben sehen das nicht. Begrenze den Dienst selbst:

```ini
# systemctl edit docker
[Service]
IPAddressDeny=10.0.0.0/8 172.16.0.0/12 192.168.0.0/16 169.254.0.0/16 100.64.0.0/10
# Brauchst du intern etwas, zum Beispiel einen DNS-Server oder eine Registry:
# IPAddressAllow=10.0.0.2
```

Lade danach mit `docker pull alpine:3.22` ein Image: Das muss weiter gehen. `docker pull 172.17.0.1:1/x` (die Adresse von
`docker0`) muss dagegen ohne Antwort hängen; meldet es sofort `connection refused`, wirkt die Grenze nicht. Lädt Docker Images
über einen Proxy, gilt sie nur für den Weg zum Proxy: Dann muss der Proxy interne Adressen sperren. Einfacher und sicherer ist ein Host, der gar
kein internes Netz erreicht.

### Selbst prüfen

```bash
docker run --rm alpine:3.22 sh -c '
  nc -zv -w3 169.254.169.254 80; nc -zv -w3 "$(ip route | awk "/^default/{print \$3}")" 22
  nc -zv -w3 smtp.gmail.com 25; nc -zv -w3 1.1.1.1 443'
```

Nur die letzte Zeile darf `open` melden.

## 4. Agent installieren

Lege den Host unter **Hosts › Host hinzufügen** an und ergänze im Befehl `--network host`, mit `userns-remap` zusätzlich
`--userns host`:

```bash
docker run -d --name con10er-agent --restart unless-stopped \
  --network host --userns host \
  -v /var/run/docker.sock:/var/run/docker.sock \
  …
```

- **`--network host`**: CON10ER Edge erreicht die Container der Kunden über den Agent. Ohne Host-Netz müsste er jedem
  Kunden-Netz beitreten und wäre dort für fremde Container erreichbar.
- **`--userns host`**: Unter `userns-remap` darf der Agent sonst weder den Docker-Socket noch das Host-Netz benutzen.

Der Host muss dem Betreiber gehören, also dem Standard-Mandanten. Solange er ein Cloud-Host ist, lässt er sich weder
löschen noch einem Mandanten zuordnen.

## 5. Host aufnehmen

Vor der Aufnahme startet CON10ER kurz einen Test-Container wie den eines Kunden.

| CON10ER prüft | Ergebnis bei einem Mangel |
|---|---|
| Agent verbunden, Docker unter Linux, kein Podman, kein Swarm | abgelehnt |
| `runsc` oder `userns-remap` aktiv, Test-Container startet | abgelehnt |
| Metadaten-Adresse `169.254.169.254` aus Containern erreichbar | abgelehnt |
| Docker-Schnittstelle (2375/2376) aus Containern erreichbar | abgelehnt |
| SSH-Port des Hosts aus Containern erreichbar | Hinweis |
| Platz für weniger als 256 Netze (Docker ohne `default-address-pools` hat etwa 31) | abgelehnt |
| Weniger als 20 GB Speicherplatz frei | Hinweis |
| Container haben kein IPv6 | Hinweis |
| Container erreichen keinen Zeitserver (`pool.ntp.org`, UDP 123) | Hinweis |
| Port 25, private Netze, Verbindungen des Docker-Dienstes | nicht prüfbar, bitte selbst prüfen |

Danach verteilt CON10ER neue Stacks auf den Cloud-Host mit dem kleinsten Anteil belegter Plätze. **Plätze** ist die
höchste Zahl an Stacks (Standard 50). Wie viele passen, hängt vor allem vom Arbeitsspeicher ab, siehe
[Wie viele Stacks passen auf einen Host?](#wie-viele-stacks-passen-auf-einen-host)

**Nichts Neues mehr annehmen** nimmt einen Host aus der Verteilung. Vorhandene Stacks laufen weiter. Mit **Host leeren** ziehen
sie um, siehe [Stacks umziehen](#8-stacks-umziehen). Entfernen lässt sich ein Host erst, wenn keine Stacks, keine Volumes von
Kunden und keine offene Löschung mehr darauf liegen. Einen Host, der nicht mehr antwortet, kannst du entfernen, sobald kein
Stack mehr zu ihm gehört.

## 6. Obergrenzen, Adressen und Sicherung

Diese Werte gelten für alle Cloud-Hosts:

- **Arbeitsspeicher, CPU-Kerne, Prozesse** je Container und **Container je Stack** setzt der Docker-Filter durch.
  Verlangt eine Compose-Datei mehr, senkt der Filter den Wert still auf die Obergrenze. Der Standard von 3072 MB reicht für alle
  Apps im Katalog; am meisten braucht Immich (je 3 GB für Server und Machine Learning).
- **Speicherplatz je Stack** (Standard 20 GB) misst CON10ER stündlich. Der Kunde und du bekommen einen Hinweis, es wird
  nichts abgeschaltet. Fotos und Hörbücher überschreiten ihn schnell.
- **Speicherplatz je Kunde** (Standard 50 GB, alle Cloud-Hosts zusammen) zählt alles: Volumes, auch anonyme und die gelöschter
  Stacks, Änderungen in Containern und die Images, die der Kunde geladen hat. Darüber lehnt CON10ER neue Images, Deploys und Stacks
  ab, bis der Kunde aufgeräumt hat. Was läuft, läuft weiter. Docker kennt keine harte Grenze: Ein Container kann bis zur nächsten
  Messung mehr schreiben. Wer das sicher verhindern will, braucht Quotas im Dateisystem des Hosts: Lege `/var/lib/docker` auf eine
  eigene Partition, am besten XFS mit Projekt-Quotas, und begrenze dort auch die Zahl der Dateien (Inodes). Millionen kleiner Dateien
  füllen einen Host, ohne dass viele GB zusammenkommen, und machen das Messen langsam.
- **Wenn das Messen scheitert:** CON10ER misst jeden Host für sich, höchstens 10 Minuten lang. Klappt es auf einem Host dreimal
  hintereinander nicht, bekommst du einen Hinweis, und die Übersicht der Cloud-Hosts zeigt ihn. Bis dahin und danach gelten für die
  Kunden die letzten Werte. Unbenutzte Images räumt CON10ER trotzdem auf.
- **Beim Stoppen** bekommt ein Container höchstens 120 Sekunden Zeit, egal was die Compose-Datei verlangt. Hält CON10ER Container selbst an
  (Sperre, Kündigung, Zurücksetzen einer Sicherung), wartet es 30 Sekunden und beendet sie dann.
- **Compose-Dateien** verarbeitet der CON10ER-Server. Wie viele Vorgänge gleichzeitig laufen, richtet sich nach seinem Arbeitsspeicher (je 4 bis
  32 Prüfungen und Deploys). Ein Kunde belegt höchstens 4 Prüfungen und 3 Deploys und nie mehr als die Hälfte; wer wartet, kommt der Reihe
  nach dran. Dateien, die durch Variablen auf mehr als 8 MB anwachsen, lehnt CON10ER ab.
- **App-Domain**, zum Beispiel `con10er.cloud`: Jeder Stack bekommt eine Adresse `<stack>-<kurzname>.con10er.cloud`. Richte
  einen DNS-Eintrag `*.con10er.cloud` auf CON10ER Edge ein und unter **DNS & Zertifikate** ein **Wildcard-Zertifikat**, am einfachsten auf dem Weg „Beim Anbieter per API“. Die
  Einstellungen der Cloud-Hosts zeigen unter der App-Domain, ob beides passt, und führen zum Einrichten. Ohne
  das Wildcard-Zertifikat braucht jede Adresse ein eigenes, und Let's Encrypt stellt je Domain nur 50 pro Woche aus. Nimm
  eine eigene Domain, auf der sonst nichts läuft: Kunden veröffentlichen darunter eigene Seiten.
- **Backup-Ziel**: ein S3-, SFTP- oder REST-Ziel. Ein Ordner auf einem Host geht nicht. Ohne Ziel gibt es keine Sicherung, und
  die Übersicht der Cloud-Hosts warnt dich.

### Wie viele Stacks passen auf einen Host?

Die Obergrenze für den Arbeitsspeicher ist keine Reservierung. Die Summe aller Obergrenzen darf deshalb **größer** sein als der
Arbeitsspeicher des Hosts, und meistens ist sie das auch: 50 Stacks mit je zwei Containern und 3072 MB ergeben 300 GB, tatsächlich
belegen kleine Web-Apps oft nur 100 bis 500 MB je Container. So ein Host kommt mit 32 oder 64 GB aus, solange nicht alle
gleichzeitig viel brauchen.

Achte dafür auf Folgendes:

- **Wirklicher Verbrauch zählt.** Die Übersicht der Cloud-Hosts zeigt den belegten Arbeitsspeicher. Bleibt er dauerhaft über etwa
  75 %, schalte **Keine neuen Stacks** ein, verringere die Plätze oder nimm einen weiteren Host auf.
- **Ist der Speicher voll, trifft es irgendwen.** Linux beendet dann den Prozess, der den Speicherplatz am besten freimacht, auch
  den eines Kunden, der nichts dafür kann. Richte etwas Swap ein (zum Beispiel 4 bis 8 GB), damit kurze Spitzen nicht gleich dazu
  führen, und einen Alarm für den Arbeitsspeicher des Hosts.
- **Fang vorsichtig an.** Setze die Plätze zuerst auf etwa ein bis zwei je GB Arbeitsspeicher und erhöhe sie, wenn du den Verbrauch deiner Kunden kennst.
- **Soll nie etwas knapp werden**, rechne streng: Plätze × Container je Stack × Obergrenze ≤ Arbeitsspeicher minus 2 GB für das System.

Für CPU-Kerne gilt dasselbe, nur harmloser: Reichen sie nicht, werden alle langsamer, beendet wird nichts.

### Wie CON10ER sichert

Die Zugangsdaten des Backup-Ziels kommen **nie auf einen Cloud-Host**. Dort liest ein Hilfscontainer ohne Netz und ohne
Zugangsdaten die Volumes und schickt sie über den Agent. `restic` läuft auf der Seite von CON10ER: im Docker des CON10ER-Servers oder,
wenn CON10ER dort keinen Zugriff auf Docker hat, auf einem anderen Host von dir, der kein Cloud-Host ist. Nur diese Stelle muss das
Backup-Ziel erreichen. Ohne sie gibt es keine Sicherung, und die Übersicht warnt dich.

- Jeder Kunde hat im Backup-Ziel ein **eigenes Repository** mit eigenem Zufallspasswort. CON10ER bewahrt es verschlüsselt auf.
  Mit dem Kunden verschwindet es. Die Passwörter stecken in der Server-Komplettsicherung: Ohne sie sind die Sicherungen nicht lesbar.
- Alle Container des Kunden, die ein Volume benutzen, stehen kurz still, auch aus anderen Stacks. Volumes über 15 GB sichert CON10ER
  im laufenden Betrieb.
- Die Reihe geht nach Kunden um, die älteste Sicherung zuerst. Ein Stack hat höchstens 1 Stunde, ein Kunde höchstens 2 Stunden je Runde.
  Was nicht klappt, versucht CON10ER nach 1 und 2 Stunden erneut.
- Zu groß sind Stacks ab 200 GB (oder schon ab dem Doppelten von **Speicherplatz je Stack**, wenn das weniger ist) oder 2 Millionen Dateien. Der
  Kunde liest das bei seinen Sicherungen, du bekommst einen Hinweis.
- Alte Sicherungen löscht CON10ER nach der eingestellten Zeit. Die **neueste erfolgreiche** Sicherung eines Stacks bleibt immer, solange es den
  Stack gibt, auch wenn danach alles fehlschlägt. Mit dem Kunden verschwinden alle.
- Vor dem **Zurücksetzen** sichert CON10ER den jetzigen Stand. Auf einem fast vollen Host lehnt es das Zurücksetzen ab, bis wieder Platz ist.
  Dateien mit Lücken (Sparse-Dateien, etwa Abbilder virtueller Festplatten) belegen danach ihre volle Größe. Der Speicherplatz des Kunden
  kann dadurch über seine Grenze wachsen.

### Domains der Kunden

Benutzt ein Kunde eine Domain, bekommt kein anderer eine Domain darunter oder darüber. Gehört `shop.de` Kunde A, kann Kunde B
weder `www.shop.de` noch `*.shop.de` eintragen. Dasselbe gilt für deine Domains: die Adresse von CON10ER, Wildcard-Zertifikate und
DNS-Zonen. Unter öffentlichen Endungen wie `co.uk` oder `github.io` zählt erst die Domain, die sich jemand registrieren kann.

Will ein Kunde zu Recht eine solche Domain benutzen, gib sie ihm in den Einstellungen der Cloud-Hosts unter **Freigegebene Domains**
frei. Zum Umhängen löschst du die Route beim einen Kunden und legst sie beim anderen an.

**Es gilt: Wer zuerst kommt.** CON10ER verlangt keinen Nachweis, dass eine Domain dem Kunden gehört, damit die Einrichtung einfach bleibt.
Solange der DNS-Eintrag nicht auf deinen Server zeigt, erreicht den Kunden darüber niemand, er belegt den Namen aber für andere. Meldet
sich der wirkliche Inhaber, gib ihm die Domain unter **Freigegebene Domains** frei und lösche die Route des ersten Kunden.

Wildcards (`*.co.uk`) und DNS-Zonen direkt auf einer öffentlichen Endung bekommen Kunden nie, auch nicht mit einer Freigabe.

## 7. Betrieb

**Speicherplatz:** CON10ER entfernt Images, die ein Kunde geladen hat und seit einem Tag nicht mehr benutzt. Ist auf einem Host
weniger als 10 % der Platte frei (auf großen Platten weniger als 20 GB), kommen dort keine neuen Stacks mehr hin, und du
bekommst einen Hinweis. Vorhandene Stacks schreiben weiter: Schaffe dann schnell Platz oder vergrößere die Platte.

> **Achtung:** Führe auf Cloud-Hosts nie `docker system prune`, `docker container prune` oder `docker volume prune -a` aus. Sie
> löschen angehaltene Container und benannte Volumes, also Daten deiner Kunden. `docker volume prune` **ohne** `-a`
> entfernt nur anonyme Volumes ohne Container.

**Updates:** Halte Kernel, Docker und gVisor aktuell. Mit `live-restore` laufen Container weiter, während Docker neu startet.

**Docker Hub:** Docker Hub begrenzt die Zahl der Downloads je IP-Adresse. Alle Kunden eines Hosts teilen sich diese Grenze: Lädt einer sehr viel,
bekommen auch andere für einige Stunden die Meldung `toomanyrequests`. Abhilfe schaffen mehrere Hosts, ein eigener Mirror
(`registry-mirrors` in `/etc/docker/daemon.json`) oder Zugangsdaten für Docker Hub, die der Kunde selbst hinterlegt.

**Abgebrochene Downloads:** Bricht ein Kunde das Laden eines Images ab, können Teile davon auf dem Host bleiben, die CON10ER keinem Kunden
zuordnet. Ein gelegentliches `docker image prune` **ohne** `-a` entfernt sie.

**Netze:** Ein Stack darf bis zu 10 Netze anlegen. Viele Stacks mit vielen Netzen können die Adressbereiche eines Hosts trotz der Prüfung
aufbrauchen; Deploys scheitern dann mit einer Meldung von Docker. Das Beispiel oben reicht für 1024 Netze.

**Host offline:** Kunden lesen „Die CON10ER Cloud ist gerade nicht erreichbar.“ Löscht jemand in dieser Zeit einen Stack oder
endet ein Vertrag, merkt sich CON10ER die Reste und entfernt sie, sobald der Host wieder da ist. Offene Löschungen stehen in
der Übersicht der Cloud-Hosts.

**Gesperrt oder gekündigt:** CON10ER hält die Container des Kunden an und setzt ihre Neustart-Regel so lange auf `no`, damit
auch ein Neustart von Docker oder des Hosts sie nicht startet. Volumes bleiben. Wird der Kunde wieder aktiv, bekommen die
Container ihre alte Regel zurück, und die angehaltenen starten. Ein Host ohne Verbindung wird nachgeholt, sobald er wieder da
ist. Starte solche Container nicht von Hand: CON10ER hält sie innerhalb einer Minute wieder an.

**Host verloren:** Antwortet ein Host nicht mehr und kommt er nicht wieder, bau seine Stacks auf anderen Hosts aus den Sicherungen neu
auf, siehe [Host verloren](#host-verloren). Die Sicherungen liegen im Backup-Ziel, je Kunde in einem eigenen Repository mit dem Namen
`con10er-cloud-<Mandanten-ID>` und je Stack mit einer Markierung (`cloud-stack:<id>`).

**Gemeinsame Volumes:** Löscht ein Kunde einen Stack mit seinen Volumes, bleibt ein Volume, das ein anderer Stack des Kunden benutzt. Er kann es
danach unter **Volumes** selbst löschen.

**Reste ohne Stack:** Findet CON10ER Container eines Kunden, deren Stack es nicht mehr gibt, entfernt es sie nach 10 Minuten und sagt
dir Bescheid. Alle Volumes bleiben, auch anonyme. Container mit einem unbekannten Kürzel meldet es nur.

> **Achtung:** Spielst du eine ältere Server-Komplettsicherung ein, kennt CON10ER die Stacks nicht, die seitdem dazugekommen sind. Es
> entfernt dann ihre Container, nicht ihre Volumes. Nimm den Agent der Cloud-Hosts vorher vom Netz, wenn du das nicht willst.

**Namen auf dem Host:** Alles, was einem Kunden gehört, beginnt mit einem zufälligen Kürzel, zum Beispiel
`cn3k2x7ab4q-shop-web-1`. Ändere diese Objekte nicht von Hand.

**Was Container sehen:** In einem Terminal kann ein Kunde über `/proc` je nach Trennung Kernzahl und Speicher des Hosts
ablesen. gVisor zeigt weniger davon.

**Was Container außerdem sehen:** Jeder Container kann die **öffentliche IP-Adresse seines Hosts** herausfinden, zum Beispiel indem er
einen Dienst wie `ifconfig.me` aufruft. Das lässt sich nicht verhindern, solange Container ins Internet dürfen. CON10ER zeigt Kunden keine
Hosts; ein Geheimnis ist die Adresse aber nicht. Zwei Kunden können daran auch erkennen, dass sie auf demselben Host liegen. Sichere den
Host deshalb so, als wäre seine Adresse bekannt: SSH nur von deinen Adressen, keine offenen Ports. Soll die Adresse des Hosts
verborgen bleiben, leite den ausgehenden Verkehr der Container über ein eigenes NAT-Gateway.

## 8. Stacks umziehen

Du findest alles unter **Einstellungen › Server › Cloud-Hosts** im Menü **…** eines Hosts. Nur Plattform-Administratoren können
umziehen. Kunden lesen währenddessen höchstens „Wartung läuft, gleich wieder da“, auch auf den Adressen ihrer Apps, und erfahren
nichts von den Hosts.

| Menüpunkt | Wann |
|---|---|
| **Stack umziehen …** | Ein einzelner Stack soll weg, zum Beispiel weil er viel Last macht. Das Ziel wählt CON10ER oder du. |
| **Host leeren …** | Wartung, voller Host, Host abschaffen: Alle Stacks ziehen nacheinander um. |
| **Host verloren …** | Der Host antwortet nicht mehr. Die Stacks starten woanders aus ihrer letzten Sicherung. |

### So läuft ein Umzug

1. CON10ER prüft Plätze, Speicherplatz, Prozessor-Art und Namen auf dem Ziel.
2. Images, Volumes und Container entstehen auf dem Ziel. Der Stack läuft solange weiter.
3. Der Stack hält an. Seine Daten gehen über den CON10ER-Server direkt auf den anderen Host; ein Backup-Ziel ist dafür nicht nötig.
4. CON10ER vergleicht Namen, Rechte, Zeiten und die Prüfsumme jeder Datei auf beiden Seiten.
5. Der Stack startet auf dem Ziel. Erst wenn er bereit ist, wechseln Adressen, Zeitpläne und alles andere dorthin.
6. Danach räumt CON10ER den alten Host auf.

Klappt etwas nicht, startet der Stack auf dem alten Host wieder, und die Reste auf dem Ziel verschwinden. Warum, steht auf der Seite.
Das gilt auch für **Abbrechen** und wenn CON10ER währenddessen neu startet: Dann geht der angefangene Stack zurück und zieht noch einmal um.

Gut zu wissen:

- **Wie lange steht ein Stack still?** So lange, wie seine Daten zum Übertragen und Vergleichen brauchen. Beide Verbindungen laufen über
  den CON10ER-Server.
- **Gemeinsame Volumes und Netze:** Stacks eines Kunden, die sich etwas teilen, ziehen zusammen um oder gar nicht.
- **Gesperrte und gekündigte Kunden:** Ihre Stacks bleiben auch auf dem Ziel angehalten.
- **Einzeln angehaltene Dienste** bleiben angehalten. Einmalige Hilfscontainer, auf die andere Dienste warten, laufen auf dem Ziel noch
  einmal, wie bei jedem Deploy.
- **Volumes ohne Stack** ziehen beim Leeren als Letztes um.
- **Images** lädt CON10ER in genau derselben Version aus der Registry. Geht das nicht, kopiert es sie von Host zu Host.
- **Nicht dabei** sind Container-Logs, Dateien außerhalb von Volumes und erweiterte Dateiattribute (xattrs, ACLs).
- **Antwortet das Ziel nicht mehr**, während der Stack dort schon starten könnte, lässt CON10ER ihn auf dem alten Host stehen, damit er
  nie zweimal läuft, und sagt dir Bescheid. Kommt das Ziel nicht wieder, wähle bei ihm **Host verloren …**, dann läuft der Stack auf dem
  alten Host weiter.

### Host verloren

1. Prüfe, dass der Host wirklich ausgefallen ist und nicht nur der Agent. CON10ER kann einen Host ohne Verbindung nicht anhalten: Laufen
   seine Container noch, gibt es den Stack so lange zweimal, bis der Host wieder verbunden ist. Schalte ihn im Zweifel beim Anbieter aus.
2. Wähle **Host verloren …**. Du siehst je Stack, von wann die letzte Sicherung ist und welche Stacks keine haben.
3. **Neu aufbauen** startet die Stacks auf anderen Hosts. Was nach der Sicherung kam, fehlt. Stacks ohne Sicherung bleiben beim
   verlorenen Host, außer du lässt sie leer neu aufbauen. Volumes ohne Namen und Volumes ohne Stack stehen in keiner Sicherung.
4. Images kommen aus der Registry, bei Tags wie `latest` also in der heutigen Version. Gibt es ein Image dort nicht mehr, bleibt
   der Stack beim verlorenen Host stehen.

Kommt der Host später zurück, entfernt CON10ER dort die Container dieser Stacks. Ihre Volumes bleiben, denn sie können neuer als die
Sicherung sein. Du bekommst eine Nachricht und entscheidest auf der Seite **Cloud-Hosts**, wann CON10ER sie löscht. Willst du vorher etwas
daraus retten, hol es auf dem Host aus dem Volume; übernehmen kann CON10ER es nicht selbst.

> **Achtung:** Hast du den Host in CON10ER ganz gelöscht, erreicht ihn CON10ER nicht mehr. Lösche dann den Server beim Anbieter, damit
> dort nichts weiterläuft.
