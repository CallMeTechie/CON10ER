# Hosts für CON10ER Cloud vorbereiten

Diese Anleitung ist für Betreiber von [CON10ER Cloud](handbuch/de/betrieb/cloud-kunden.md): Auf **Cloud-Hosts** laufen
die Stacks deiner Kunden nebeneinander. Du bindest einen eigenen Linux-Host wie gewohnt über den Agent an und nimmst ihn
danach in die CON10ER Cloud auf. Kunden sehen diese Hosts nie. Sie sehen nur „CON10ER Cloud“.

Kunden dürfen beliebige Images starten. Behandle jeden Container deshalb als fremd und möglicherweise feindlich. Der
Docker-Filter von CON10ER verhindert privilegierte Container, Host-Pfade, Host-Ports und den Zugriff auf andere Kunden. Den
Rest – Kernel, Netz und Speicherplatz – musst du auf dem Host selbst absichern.

## Kurzfassung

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
`/etc/docker/daemon.json` ein (nächster Abschnitt). Prüfe danach:

```bash
docker run --rm --runtime runsc alpine:3.22 dmesg | head -3   # nennt gVisor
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

Hast du IPv6 für Docker eingeschaltet, brauchst du dieselben Regeln mit `ip6tables` (private Netze: `fc00::/7`,
`fe80::/10`). Ohne diese Einstellung haben Container kein IPv6.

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

Lade danach mit `docker pull alpine:3.22` ein Image, um die Regel zu prüfen. Einfacher und sicherer ist ein Host, der gar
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
| Platz für weniger als 256 Netze | Hinweis |
| Weniger als 20 GB Speicherplatz frei | Hinweis |
| Port 25, private Netze, Verbindungen des Docker-Dienstes | nicht prüfbar, bitte selbst prüfen |

Danach verteilt CON10ER neue Stacks auf den Cloud-Host mit dem kleinsten Anteil belegter Plätze. **Plätze** ist die
höchste Zahl an Stacks (Standard 50). Wähle sie so, dass der Host auch dann reicht, wenn viele Stacks gleichzeitig ihre
Obergrenze ausschöpfen.

**Keine neuen Stacks** nimmt einen Host aus der Verteilung, zum Beispiel vor der Wartung. Vorhandene Stacks laufen weiter,
CON10ER zieht sie nicht um. Entfernen lässt sich ein Host erst, wenn kein Stack und keine offene Löschung mehr darauf liegt.

## 6. Obergrenzen, Adressen und Sicherung

Diese Werte gelten für alle Cloud-Hosts:

- **Arbeitsspeicher, CPU-Kerne, Prozesse** je Container und **Container je Stack** setzt der Docker-Filter durch.
  Von den Apps im Katalog verlangt nur Immich mehr als den Standard von 2048 MB (je 3 GB für Server und Machine Learning);
  der Filter senkt das auf die Obergrenze. Fotos und Hörbücher überschreiten auch den Speicherplatz (Standard 20 GB) schnell.
- **Speicherplatz je Stack** misst CON10ER stündlich. Docker kann ihn nicht hart begrenzen: Der Kunde und du bekommen einen
  Hinweis, es wird nichts abgeschaltet. Behalte den Speicherplatz des Hosts deshalb selbst im Auge.
- **App-Domain**, zum Beispiel `con10er.cloud`: Jeder Stack bekommt eine Adresse `<stack>-<kurzname>.con10er.cloud`. Richte
  einen DNS-Eintrag `*.con10er.cloud` auf CON10ER Edge ein und unter **DNS & Zertifikate** ein **Wildcard-Zertifikat**. Ohne
  das Wildcard-Zertifikat braucht jede Adresse ein eigenes, und Let's Encrypt stellt je Domain nur 50 pro Woche aus. Nimm
  eine eigene Domain, auf der sonst nichts läuft: Kunden veröffentlichen darunter eigene Seiten.
- **Backup-Ziel**: ein S3-, SFTP- oder REST-Ziel, das alle Cloud-Hosts erreichen. Ein Ordner auf einem Host geht nicht.
  CON10ER sichert jede Nacht die Volumes jedes Stacks und hält ihn dafür kurz an. Ohne Ziel gibt es keine Sicherung, und die
  Übersicht der Cloud-Hosts warnt dich. Liegt das Ziel in einem privaten Netz, gib es in der Firewall nur für den Host frei
  und beachte, dass der Sicherungs-Container im Container-Netz läuft.

## 7. Betrieb

**Images aufräumen:** Alte Images belegen mit der Zeit viel Platz. Geeignet ist ein wöchentlicher Auftrag:

```bash
docker image prune -af --filter "until=168h"
```

> **Achtung:** Führe auf Cloud-Hosts nie `docker system prune`, `docker container prune` oder `docker volume prune -a` aus. Sie
> löschen angehaltene Container und benannte Volumes, also Daten deiner Kunden. `docker volume prune` **ohne** `-a`
> entfernt nur anonyme Volumes ohne Container.

**Updates:** Halte Kernel, Docker und gVisor aktuell. Mit `live-restore` laufen Container weiter, während Docker neu startet.

**Host offline:** Kunden lesen „Die CON10ER Cloud ist gerade nicht erreichbar.“ Löscht jemand in dieser Zeit einen Stack oder
endet ein Vertrag, merkt sich CON10ER die Reste und entfernt sie, sobald der Host wieder da ist. Offene Löschungen stehen in
der Übersicht der Cloud-Hosts.

**Gesperrt oder gekündigt:** CON10ER hält die Container des Kunden an und setzt ihre Neustart-Regel so lange auf `no`, damit
auch ein Neustart von Docker oder des Hosts sie nicht startet. Volumes bleiben. Wird der Kunde wieder aktiv, bekommen die
Container ihre alte Regel zurück, und die angehaltenen starten. Ein Host ohne Verbindung wird nachgeholt, sobald er wieder da
ist. Starte solche Container nicht von Hand: CON10ER hält sie innerhalb einer Minute wieder an.

**Host verloren:** CON10ER zieht Stacks nicht selbst um. Die Sicherungen liegen im Backup-Ziel mit den Markierungen
`cloud-tenant:<id>` und `cloud-stack:<id>`.

**Namen auf dem Host:** Alles, was einem Kunden gehört, beginnt mit einem zufälligen Kürzel, zum Beispiel
`cn3k2x7ab4q-shop-web-1`. Ändere diese Objekte nicht von Hand.

**Was Container sehen:** In einem Terminal kann ein Kunde über `/proc` je nach Trennung Kernzahl und Speicher des Hosts
ablesen. gVisor zeigt weniger davon.
