---
title: Wildcard beim Anbieter
summary: Einen Wildcard-Eintrag bei Cloudflare, Hetzner, INWX, IONOS, OVH, deSEC, Strato oder einem anderen Anbieter setzen, das API-Token anlegen und live prüfen.
order: 30
related: [dns/weg-waehlen, dns/dyndns, dns/probleme]
open_in: /domains/dns/new?way=wildcard
open_in_label: DNS einrichten: Wildcard
keywords: [wildcard, stern, api token, cloudflare, hetzner, inwx, ionos, ovh, ovhcloud, dienstkonto, service account, client-id, iam, richtlinie, desec, strato, a-record, aaaa, gatecontrol]
updated: 0.13.0
---

Beim Wildcard-Weg bleibt deine Domain bei deinem DNS-Anbieter. Du setzt einmal `*.example.de` auf die IP von GateControl, und jedes Projekt unter `example.de` ist ohne weitere DNS-Arbeit erreichbar.

## Einrichten {#einrichten}

1. Öffne **Domains › DNS & Zertifikate** und klicke auf **Zone einrichten (geführt)**, dann **Zum Wildcard-Weg**. [In CON10ER öffnen: Wildcard einrichten](app:/domains/dns/new?way=wildcard)
2. Trag deine Domain ein, z. B. `example.de`. CON10ER schaut nach, welche Nameserver sie hat, und schlägt den Anbieter vor („Erkannt über die Nameserver von example.de“).
3. Wähle den **DNS-Anbieter**. Bei Cloudflare, Hetzner, INWX, IONOS, OVH und deSEC kann CON10ER Einträge über die API setzen; bei Strato und anderen trägst du sie selbst ein.
4. Hinterlege das **API-Token** (siehe unten) und klicke auf **Prüfen**.
5. Im Schritt **Wildcard-Eintrag prüfen** siehst du Soll und Ist. Klicke auf **Per API eintragen** oder trage die Einträge selbst ein: Name `*`, Typ `A` mit der IPv4 von GateControl und, falls vorhanden, Typ `AAAA` mit seiner IPv6, TTL 300.
6. Sobald die Einträge sichtbar sind, wird **Fertig** aktiv.

## API-Token {#token}

Das Token braucht CON10ER, um die Wildcard per API zu setzen, für DynDNS und für [Wildcard-Zertifikate](hb:domains/wildcard-zertifikate#anbieter-api). Es wird verschlüsselt gespeichert und nie wieder angezeigt. Gib dem Token so wenig Rechte wie möglich – nur die eine Zone, nur DNS.

### Cloudflare {#cloudflare}

Im Cloudflare-Dashboard: **Mein Profil › API-Tokens › Token erstellen**, Vorlage **DNS-Zone bearbeiten**. Unter **Zonenressourcen** nur die eine Zone auswählen. Den angezeigten Token kopierst du in CON10ER. Achte darauf, dass Einträge, die CON10ER prüft, auf **Nur DNS** (graue Wolke) stehen; über den Cloudflare-Proxy gerouteter Verkehr zeigt eine andere IP.

### Hetzner {#hetzner}

Hetzner verwaltet DNS-Zonen in der Hetzner Console. Lege im Projekt, in dem deine Zone liegt, unter **Sicherheit › API-Tokens** ein Token mit **Lesen & Schreiben** an. CON10ER nutzt die Hetzner-Cloud-API (`api.hetzner.cloud`) für Zonen und Records.

### INWX {#inwx}

INWX arbeitet mit Benutzername und Passwort. Lege im INWX-Konto am besten einen eigenen **API-Benutzer** ohne Zwei-Faktor-Anmeldung an, der nur DNS darf, und trage ihn in CON10ER als `benutzer:passwort` ein. Konten mit zweitem Faktor lehnt CON10ER mit einem Hinweis ab.

### IONOS {#ionos}

Im IONOS-Entwicklerportal einen **API-Schlüssel** erzeugen. Er besteht aus Präfix und Secret; in CON10ER trägst du beides als `präfix.secret` ein. Die Domain muss im selben Vertrag liegen.

### OVH {#ovh}

Für OVH gibt es zwei Arten von Zugang. Das **Dienstkonto** ist der einfachere Weg: Es gilt für alle Zonen, die du ihm gibst, und läuft nicht ab. Die **drei Schlüssel** gelten für genau eine Zone.

**Dienstkonto anlegen (empfohlen)**

1. Lege im OVHcloud-Kundencenter ein **Dienstkonto** (Service Account) an, z. B. `CON10ER`. Du bekommst eine **Client-ID** wie `EU.0123456789abcdef` und ein **Client-Secret**. OVH zeigt das Secret nur einmal.
2. Erstelle dort eine **Richtlinie** (IAM). Identität: das Dienstkonto. Produkttyp: DNS-Zone. Ressourcen: alle deine DNS-Zonen oder nur bestimmte. Erlaube genau diese Aktionen (in CON10ER mit **Kopieren**):

```text
dnsZone:apiovh:get
dnsZone:apiovh:record/get
dnsZone:apiovh:record/create
dnsZone:apiovh:record/delete
dnsZone:apiovh:refresh
```

3. Öffne in CON10ER **Domains › DNS & Zertifikate** und klicke auf **OVH-Dienstkonto verbinden**. [In CON10ER öffnen: OVH-Dienstkonto verbinden](app:/domains/dns/ovh)
4. Wähle die **Region** deines OVH-Kontos, trag Client-ID und Client-Secret ein und klicke auf **Zonen anzeigen**.
5. Hake die Zonen an, die CON10ER verwalten soll, und klicke auf **Zonen übernehmen**.

Beim Übernehmen legt CON10ER keinen DNS-Eintrag an. Eine Zone, die schon eingerichtet ist, bekommt nur den neuen Zugang. Zonen, für die CON10ER selbst der DNS-Server ist, bleiben unverändert. Du kannst das Dienstkonto auch bei einer einzelnen Zone eintragen: Anbieter **OVH**, Art **Dienstkonto**.

**Weitere Domains**

Kommt bei OVH eine Domain dazu, prüfe zuerst die Richtlinie: Enthält sie nur bestimmte Zonen, füge die neue als Ressource hinzu. Klicke dann bei einer OVH-Zone auf **Zonen neu abrufen**, hake die neue Zone an und übernimm sie. Den Zugang gibst du nicht noch einmal ein.

**Wenn die Prüfung einen Fehler meldet**

| Meldung | Lösung |
|---|---|
| Client-ID oder Client-Secret ist falsch, oder andere Region | Werte neu kopieren, Region prüfen. Ist das Secret weg, lege ein neues Dienstkonto an. |
| Es fehlt das Recht `dnsZone:apiovh:…` | Die genannte Aktion in der Richtlinie erlauben. |
| Die Zone gibt es in diesem OVH-Konto nicht, oder sie fehlt bei den Ressourcen | Die Zone in der Richtlinie als Ressource hinzufügen. |
| Ob CON10ER Einträge anlegen darf, zeigt erst der erste Eintrag | Kein Fehler: OVH hat die Frage nach den Schreibrechten nicht beantwortet. |

**KI-Assistent**

Bei jeder Zone, in die CON10ER schreiben kann, gibt es den Schalter **Assistent darf hier selbständig Adressen anlegen**. Er ist aus, bis du ihn einschaltest, auch nach dem Import einer Komplettsicherung. Nur ein Mensch in seiner eigenen Anmeldung kann ihn umlegen, nicht der Assistent und kein API-Token. Ohne Zugang zum Anbieter geht er von selbst aus.

**Drei Schlüssel**

Wähle bei der Zone **Drei Schlüssel**. CON10ER gibt dir einen Link, bei dem alles schon ausgefüllt ist:

1. Wähle die **Region** und klicke auf **Schlüssel bei OVH erstellen**. Melde dich bei OVH an. Die Rechte sind schon eingetragen und gelten nur für die DNS-Einträge dieser einen Zone.
2. Gib der Anwendung einen Namen, z. B. `CON10ER`, wähle bei der Gültigkeit **unbegrenzt** und erstelle die Schlüssel.
3. Kopiere **Application Key**, **Application Secret** und **Consumer Key** in CON10ER und klicke auf **Prüfen**. OVH zeigt sie nur einmal an.

Der Zugang darf Einträge der Zone lesen, anlegen und löschen und die Zone neu laden (`/domain/zone/<zone>/record` und `/refresh`), sonst nichts. Hast du eine begrenzte Gültigkeit gewählt, zeigt CON10ER das Ablaufdatum an; danach brauchst du neue Schlüssel. Nicht mehr gebrauchte Zugänge löschst du in deinem OVH-Konto.

### deSEC {#desec}

Bei deSEC unter **Token Management** ein Token anlegen, am besten auf die Domain beschränkt. deSEC akzeptiert keine TTL unter 3600 Sekunden; CON10ER setzt dort 3600.

### Strato {#strato}

Strato bietet keine API für DNS-Einträge. Trage den Wildcard-Eintrag im Kunden-Login unter **Domainverwaltung** selbst ein. CON10ER prüft trotzdem live, ob er ankommt. DynDNS über die API geht hier nicht.

### Andere Anbieter {#andere}

Jeder Anbieter, der A- und AAAA-Einträge mit `*` als Name erlaubt, funktioniert. Trag die Einträge in seiner Oberfläche ein; CON10ER prüft sie live.

## Live-Prüfung {#pruefen}

CON10ER fragt alle 15 Sekunden `1.1.1.1`, `8.8.8.8` und die Nameserver deiner Zone (ohne Zwischenspeicher) nach `*.example.de`. Zusätzlich fragt es einen zufälligen Namen wie `zufall-4c1e.example.de`: Löst der auf deine IP auf, greift die Wildcard wirklich. Die Spalte **Gefunden (live)** zeigt, was die Welt gerade sieht.

## Per API eintragen {#per-api}

**Per API eintragen** setzt die Wildcard-Einträge (A und AAAA) über das Token. Vorhandene Werte für denselben Namen ersetzt CON10ER; andere Einträge der Zone bleiben unberührt. Jede Änderung steht im Audit-Log. Auch der KI-Assistent kann das erledigen – als Plan, den du freigibst.

## Zertifikate {#dns-01}

Zertifikate holt GateControl per HTTP-01 pro Hostname. Ist **CON10ER Edge** der Eingang, holt CON10ER mit demselben API-Zugang auch ein [Wildcard-Zertifikat](hb:domains/wildcard-zertifikate#anbieter-api) (Edition Pro).
