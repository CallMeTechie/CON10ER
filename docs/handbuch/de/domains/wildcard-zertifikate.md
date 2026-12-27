---
title: Wildcard-Zertifikate
summary: Ein Zertifikat für *.example.de und example.de per DNS-01 für CON10ER Edge – per API beim Anbieter, Zone im CON10ER-DNS, eigener DNS-Server per RFC 2136 oder CNAME-Delegation beim Anbieter, mit Live-Prüfung und Fehlersuche.
order: 43
related: [domains/edge, dns/dns-server, dns/wildcard, domains/eingang]
open_in: /domains/dns/wildcard
open_in_label: Domains › DNS & Zertifikate › Wildcard
keywords: [wildcard, wildcard-zertifikat, dns-01, api, ovh, acme, lets encrypt, _acme-challenge, cname, delegation, rfc 2136, nsupdate, tsig, bind, knot, powerdns, inwx, pro, lizenz]
updated: 0.11.0
questions: Wie bekomme ich ein Wildcard-Zertifikat? | Wie geht es per API bei OVH, Hetzner oder Cloudflare? | Was trage ich beim Anbieter für die CNAME-Delegation ein? | Wie richte ich RFC 2136 mit TSIG ein? | Warum bleibt mein Wildcard-Zertifikat auf „wartet“?
---

Ein Wildcard-Zertifikat gilt für alle Namen direkt unter einer Domain: `*.example.de` deckt `shop.example.de` und `cloud.example.de` ab, CON10ER nimmt `example.de` selbst mit dazu. Das spart Ausstellungen bei Let’s Encrypt und verrät keine Hostnamen in den öffentlichen Zertifikatslogs. Routen von CON10ER Edge unter der Domain nutzen das Wildcard-Zertifikat automatisch und brauchen kein eigenes mehr. Namen zwei Ebenen tiefer (`a.b.example.de`) deckt es nicht ab; sie bekommen weiter ein eigenes Zertifikat.

Wildcard-Zertifikate gehören zur Edition **Pro** und gelten nur für **CON10ER Edge** als Eingang. Let’s Encrypt stellt sie nur mit dem Nachweis **DNS-01** aus: CON10ER muss einen TXT-Eintrag `_acme-challenge.example.de` setzen können.

## Weg wählen {#wege}

Öffne **Domains › DNS & Zertifikate** und klicke rechts auf **Wildcard einrichten**, oder wähle unten unter **Zonen und Wildcards** eine Zone. [In CON10ER öffnen: Wildcard](app:/domains/dns/wildcard)

| Weg | Wann | Was du tust |
|---|---|---|
| **Beim Anbieter per API** | Die Zone liegt bei Cloudflare, Hetzner, INWX, IONOS, OVH oder deSEC. | Einmal einen API-Zugang hinterlegen. CON10ER setzt den TXT-Eintrag selbst und löscht ihn wieder. |
| **Zone im CON10ER-DNS** | Die Domain liegt in einer Zone, für die CON10ER der DNS-Server ist (z. B. `apps.example.de`). | Nichts. CON10ER setzt den TXT-Eintrag direkt in der eigenen Zone. |
| **Eigener DNS-Server: RFC 2136** | Die Zone liegt auf deinem DNS-Server (BIND, Knot, PowerDNS …). | Einen TSIG-Schlüssel anlegen, der nur `_acme-challenge` ändern darf, und in CON10ER eintragen. |
| **Zone beim Anbieter: CNAME-Delegation** | Die Zone liegt bei einem Anbieter ohne API-Anbindung (z. B. Strato), oder du willst CON10ER keinen Zugang geben, und CON10ER hat eine eigene Zone. | Einmal einen CNAME beim Anbieter eintragen. Ein API-Token des Anbieters braucht CON10ER nicht. |

## Beim Anbieter per API {#anbieter-api}

1. Wähle die Domain, z. B. `example.de`, und den Weg **Beim Anbieter per API**.
2. Prüfe die **Zone beim Anbieter**. Für `shop.example.de` ist das meist `example.de`. Den Anbieter erkennt CON10ER an den Nameservern.
3. Trag den API-Zugang ein und klicke auf **Zugang prüfen und speichern**. Wo du ihn bekommst, steht unter [API-Token](hb:dns/wildcard#token); für OVH nimmst du am besten ein Dienstkonto, siehe [OVH](hb:dns/wildcard#ovh). Hast du die Zone schon mit Zugang eingerichtet, nimmt CON10ER diesen.
4. Die **Live-Prüfung** setzt einen Testeintrag, wartet, bis alle Nameserver der Zone ihn zeigen, und löscht ihn wieder. Fehlt etwas, siehst du genau was: Zugang, Zone im Konto oder ein Recht. „Ausstehend“ heißt nur, dass der Anbieter noch einen Moment braucht.
5. Klicke auf **Zertifikat jetzt holen** oder **Später automatisch**.

CON10ER schreibt nur TXT-Einträge unter `_acme-challenge.<domain>`. Andere TXT-Einträge unter diesem Namen, etwa von einem zweiten Server, bleiben unberührt. Let’s Encrypt fragt CON10ER erst, wenn alle erreichbaren Nameserver der Zone den Eintrag zeigen; sonst bricht es nach 3 Minuten ab und versucht es später erneut.

Der Zugang gehört zur Zone und gilt auch für die [Wildcard-Einträge](hb:dns/wildcard) (A und AAAA). CON10ER speichert ihn verschlüsselt und zeigt ihn nie wieder an. Wechselst du den Anbieter der Zone, löscht CON10ER den alten Zugang.

## Zone im CON10ER-DNS {#con10er-dns}

1. Wähle die Domain, z. B. `apps.example.de`, und den Weg **Zone im CON10ER-DNS**.
2. Die Live-Prüfung zeigt, ob der DNS-Server von CON10ER lauscht, ob die Zone delegiert ist und ob ein Test-TXT bei 1.1.1.1, 8.8.8.8, 9.9.9.9 und OpenDNS ankommt.
3. Klicke auf **Zertifikat jetzt holen** oder **Später automatisch**.

Hat die Zone einen zweiten Nameserver, kennt er den kurzlebigen TXT-Eintrag nicht. Fragt Let’s Encrypt ihn, scheitert die Prüfung; CON10ER versucht es später erneut. Nimm in diesem Fall den Weg über RFC 2136 auf dem zweiten Server oder verzichte für diese Zone auf den zweiten Nameserver.

## CNAME-Delegation beim Anbieter {#cname}

Die Zone bleibt bei deinem Anbieter, das Token auch. Du leitest nur den Namen der Challenge in eine Zone von CON10ER um:

```
_acme-challenge.example.de.  300  IN  CNAME  example-de.acme.apps.example.de.
```

Das Ziel zeigt CON10ER genau so an (Punkte der Domain werden zu Bindestrichen, dahinter `acme.` und deine CON10ER-Zone). Mit **Kopieren** übernimmst du den Eintrag.

1. Wähle die Domain, z. B. `example.de`, und den Weg **Zone beim Anbieter: CNAME-Delegation**. Hast du mehrere Zonen im CON10ER-DNS, wählst du die Ziel-Zone.
2. Trag den CNAME beim Anbieter ein. Bei INWX: **Nameserver › example.de › Eintrag hinzufügen**, Typ `CNAME`, Name `_acme-challenge`, Ziel wie angezeigt, TTL 300. Bei anderen Anbietern heißt das Feld oft „Host“ oder „Subdomain“.
3. Die **Live-Prüfung** (alle 30 Sekunden) fragt 1.1.1.1, 8.8.8.8, 9.9.9.9, OpenDNS und den Nameserver des Anbieters nach dem CNAME und schickt einen Test-TXT über die Delegation („Probe kommt an“).
4. Klicke auf **Zertifikat jetzt holen** oder **Später automatisch**. Mit „Später automatisch“ wartet CON10ER, bis der CNAME sichtbar ist, und fragt Let’s Encrypt erst dann.

Gibt es unter `_acme-challenge.example.de` noch einen alten TXT-Eintrag, lösch ihn: Ein Name darf neben einem CNAME keine anderen Einträge haben.

## RFC 2136 mit TSIG {#rfc2136}

CON10ER schreibt per dynamischem Update (RFC 2136) nur den TXT-Eintrag `_acme-challenge.<domain>` und entfernt ihn nach der Prüfung wieder. Lege dafür einen eigenen Schlüssel an und gib ihm nur dieses Recht.

Beispiel für BIND:

```
key "acme-con10er" {
  algorithm hmac-sha256;
  secret "<base64-Secret, z. B. aus tsig-keygen acme-con10er>";
};
zone "example.de" {
  type primary;
  file "/var/lib/bind/example.de.db";
  update-policy { grant acme-con10er name _acme-challenge.example.de. TXT; };
};
```

In CON10ER trägst du ein: **DNS-Server** (Name oder IP, Port 53, wenn nichts anderes angegeben ist), optional die **Zone** (leer: CON10ER fragt den Server nach der SOA), **TSIG-Schlüsselname**, **Verfahren** (hmac-sha256, -sha384 oder -sha512) und das **Secret**. Das Secret speichert CON10ER verschlüsselt; es erscheint weder in der Oberfläche noch im Audit-Log. Beim Ändern lässt du das Feld leer, um es zu behalten.

Die Live-Prüfung macht ein echtes Test-Update: zuständige Zone (SOA), Update mit TSIG, Testeintrag auf dem Server sichtbar, Testeintrag wieder entfernt. Läuft deine Zone über mehrere Server, wartet CON10ER vor der Prüfung durch Let’s Encrypt, bis der Eintrag auf dem angegebenen Server sichtbar ist.

## Erneuerung und Status {#erneuerung}

CON10ER erneuert ein Wildcard-Zertifikat, wenn weniger als 30 Tage übrig sind. Schlägt das fehl, wartet es länger zwischen den Versuchen (10 Minuten, dann bis zu 12 Stunden) und schickt eine Benachrichtigung „Zertifikat nicht ausgestellt“; läuft es in weniger als 14 Tagen ab, kommt „Zertifikat läuft ab“. Ein noch gültiges Zertifikat bleibt so lange in Betrieb.

Unter **Zonen und Wildcards** siehst du pro Zone: „wird eingerichtet“ (Weg gewählt, noch nicht eingeschaltet), „wartet auf Ausstellung“, „*.apps gültig bis …“ oder „Fehler beim Holen“. In der Domain-Übersicht zeigen Routen unter der Wildcard das Wildcard-Zertifikat an. Hat ein Wildcard-Zertifikat weniger als 7 Tage Restlaufzeit, holt Edge für die Routen darunter wieder eigene Zertifikate (HTTP-01), damit nichts ausfällt.

## Ohne Pro-Lizenz {#lizenz}

Ohne Pro-Lizenz richtest du keine neuen Wildcard-Zertifikate ein und holst keine neuen. Bestehende Zertifikate laufen bis zu ihrem Ablauf weiter, werden aber nicht erneuert. Etwa eine Woche vor Ablauf bekommen die Routen darunter wieder eigene Zertifikate per HTTP-01 (dafür muss Port 80 erreichbar sein). Entfernen kannst du ein Wildcard-Zertifikat jederzeit.

## Mit GateControl als Eingang {#gatecontrol}

GateControl holt Zertifikate pro Hostname per HTTP-01. Wildcard-Zertifikate per DNS-01 bräuchten in GateControl die Erweiterung „DNS-01 für Routen-Zonen“; die gibt es noch nicht. Du kannst den Weg in CON10ER schon vorbereiten; das Zertifikat holt CON10ER, sobald CON10ER Edge der Eingang ist (**Domains › Eingang**).

## Mit dem Assistenten {#assistent}

Den API-Zugang beim Anbieter hinterlegst du selbst; der Assistent sieht ihn nie. Der Assistent liest mit `wildcard_list` und prüft mit `wildcard_check`. `wildcard_create` ist ein kritischer Schritt mit Freigabe; bei der CNAME-Delegation plant er danach einen Schritt für dich („CNAME bei INWX eintragen …“) und macht weiter, sobald der CNAME sichtbar ist. Ein TSIG-Secret gibst du selbst in einem Formular ein; der Assistent sieht es nicht.

## Fehlersuche {#probleme}

| Meldung | Ursache und Abhilfe |
|---|---|
| „Zugang gültig“ mit Fehler | Schlüssel falsch, abgelaufen oder gelöscht. Neuen Zugang anlegen und über **Zugang ändern** eintragen. |
| „Zone … im Konto“ mit Fehler | Der Zugang gehört zu einem anderen Konto, oder die Zone heißt beim Anbieter anders. |
| „Rechte für die Zone“ mit Fehler | Dem Zugang fehlt das genannte Recht. Beim OVH-Dienstkonto die genannte Aktion in der Richtlinie erlauben, bei den drei Schlüsseln neue über den Link in CON10ER erstellen. |
| „Kein CNAME im Weg“ mit Fehler | Unter `_acme-challenge` steht noch ein CNAME einer früheren Delegation. Lösch ihn beim Anbieter. |
| „der CNAME … ist noch nicht sichtbar“ | Eintrag fehlt oder alte Antworten sind noch im Cache (TTL). Eintrag prüfen, ein paar Minuten warten. |
| „der CNAME … zeigt auf … statt auf …“ | Tippfehler im Ziel oder ein alter Eintrag. Ziel mit **Kopieren** neu übernehmen. |
| „der DNS-Server lehnt den TSIG-Schlüssel ab“ / NOTAUTH | Schlüsselname, Verfahren oder Secret stimmen nicht mit dem Server überein. |
| REFUSED | Der Schlüssel darf den Namen nicht ändern: `update-policy` prüfen (Name `_acme-challenge.<domain>.`, Typ TXT). |
| „der DNS-Server von CON10ER lauscht nicht auf Port 53“ | Port 53 belegt oder `CON10ER_DNS=off`; siehe [CON10ER als DNS-Server](hb:dns/dns-server). |
| „die Zone … ist noch nicht an CON10ER delegiert“ | NS- und Glue-Einträge bei der übergeordneten Zone fehlen; siehe [Was ist DNS-Delegation?](hb:dns/delegation). |
| „TXT-Eintrag _acme-challenge nicht gefunden oder falsch“ | Let’s Encrypt sieht den Eintrag nicht, z. B. ein zweiter Nameserver ohne den Eintrag. |
| „Ratenlimit der CA erreicht“ | Zu viele Versuche; CON10ER wartet automatisch länger. |
