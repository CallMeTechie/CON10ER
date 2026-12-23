# Fernsupport (0.6.0) – Relay, Protokoll und Token

Fernsupport lässt den Hersteller-Support (CON10ER) für begrenzte Zeit in die
Installation eines Kunden schauen – nur mit dessen Freigabe. Beteiligt sind
drei Teile:

| Teil | Wo | Aufgabe |
|---|---|---|
| **Installation** | beim Kunden | Freigabe (Hilfe & Support › Fernsupport), baut **selbst** eine ausgehende Verbindung zum Relay auf, prüft jedes Token selbst, öffnet die Ansicht „vendor“, protokolliert alles |
| **Relay** `con10er-relay` | `support.con10er.com` (Stack auf con10er-prod hinter CON10ER Edge) | nimmt Installationen an, vergibt Support-Codes, leitet den Browser des Supports durch die Verbindung der Installation; speichert nichts auf Platte |
| **Shop** | `con10er.com` › Admin › Fernsupport | meldet den Support an, signiert kurzlebige Tokens (Ed25519), listet aktive Freigaben |

Die Installation öffnet **nie** einen eingehenden Port. Ein Code allein öffnet
nichts: Es braucht zusätzlich ein Token, das nur der Shop signieren kann – und
das sowohl das Relay als auch die Installation prüfen.

## Ablauf

1. Ein Betreiber (oder, wenn erlaubt, ein Mandanten-Admin) gibt frei: Dauer
   (1 Std., 24 Std., 7 Tage), Umfang (`read`/`write`), Mandanten.
2. Die Installation wählt `wss://support.con10er.com/v1/installations/connect`
   (`CON10ER_SUPPORT_RELAY_URL`), öffnet darüber yamux, schickt auf dem ersten
   Stream `hello` und bekommt `registered` mit dem Code (`C10-4827-KQ`).
3. Der Kunde gibt den Code dem Support (Ticket).
4. Der Support meldet sich im Shop an, gibt den Code ein („Freigabe suchen“
   über die Liste des Relays), klickt **Verbinden**. Der Shop signiert ein
   Token `scope=connect` mit diesem Code und lässt den Browser es per
   **Formular-POST** an `https://support.con10er.com/v1/vendor/connect` schicken
   (Feld `token`, nie in der URL).
5. Das Relay prüft Token und jti, findet die Registrierung zum Code und fragt
   die Installation (`vendor_connect` mit dem Token). Die Installation prüft das
   Token **selbst** (Signatur mit `CON10ER_SUPPORT_VENDOR_KEYS`, Audience,
   Code, Ablauf, jti einmalig in ihrer Datenbank, gebundene Person) und
   antwortet mit `vendor_accept` und einem Sitzungsgeheimnis.
6. Das Relay legt eine eigene Herkunft (Origin) für diese Sitzung an
   (`https://<zufall>.support.con10er.com` oder einen freien Pool-Host),
   leitet mit einer Einmal-Nonce dorthin, setzt dort das Cookie
   `__Host-c10_relay` und reicht ab jetzt jede Anfrage dieses Browsers über
   die Verbindung der Installation weiter (HTTP und WebSockets).
7. Die Installation zeigt die Oberfläche als Ansicht „vendor“: roter Rahmen,
   Leiste „Fernsupport bei <Kunde> · über support.con10er.com“, „Trennen“.
8. „Sofort trennen“, Ablauf, Ausschalten unter Support-Zugänge oder Trennen
   durch den Support beenden die Ansicht; die Installation schickt
   `vendor_end` bzw. schließt die Verbindung – alle Streams (auch
   Log-Streams und Terminals) enden sofort.

## Sicherheitsmodell

- **Keine eingehenden Ports** beim Kunden. Die Installation spricht nur
  ausgehend mit dem Relay (WebSocket, darüber yamux).
- **Zwei Schlüssel**: Code (vom Kunden) + Token (vom Shop). Beide müssen
  passen; das Token gilt höchstens 5 Minuten und genau einmal (jti im Relay bis
  zum Ablauf, in der Installation in `support_token_uses`).
- **Die Installation prüft selbst.** Ein kompromittiertes Relay kann ohne
  gültiges Shop-Token niemanden hineinlassen; es kann ein Token höchstens
  einmal vor dem Ablauf benutzen, das es ohnehin weiterleiten sollte.
- **Bindung an eine Person**: Die erste Support-Person (E-Mail aus `sub`)
  wird an die Freigabe gebunden; andere Personen werden mit demselben Code
  abgelehnt. Eine neue Verbindung derselben Person ersetzt die alte.
- **Rechte**: Ansicht „vendor“ = Rechte der Mandanten-Admins in den
  freigegebenen Mandanten, ohne alles der Plattform, geschnitten mit einer
  festen Obergrenze (`vendorPermissions` in `internal/server/remotesupport.go`).
  Tresor (0.8.0, `vendorVaultPermissions`): „Nur ansehen“ liest nur die
  Metadaten (Namen, Zweck, Verwendung), „Ändern erlauben“ legt zusätzlich
  Einträge der Arten secret, token und userpass an, speichert Werte (nur
  Wert, Benutzername, Beschreibung) und verknüpft Stack-Secrets
  (`vendorVaultWrite`). Löschen nie (`errRemoteVaultDelete` im Handler, im
  Werkzeug, in Plänen), Klartext nie.
  Nie: Benutzer, Rollen, Tokens, Einstellungen, Secret-Werte,
  Audit-Log und Benachrichtigungskanäle des Kunden, Support-Paket, Assistent, Freigaben, Restores, Git-/Registry-Zugangsdaten,
  Domains/DNS, Host-Shell, Server-Ebene. „Nur ansehen“ sperrt zusätzlich jede
  Änderung, Terminals und Downloads vor dem Handler (`viewRefusal`).
- **Erreichbare Pfade**: Über das Relay sind nur Web-Oberfläche und
  `/api/v1` erreichbar, nie `/agent/`, `/hooks/`, `/mcp`, `/oauth/`,
  `/.well-known/`, `/metrics`, `/edge/`, `/status/`. `Authorization` und das
  Sitzungs-Cookie der Installation werden entfernt; der Support hat kein Konto
  auf dem Server.
- **Eigene Herkunft pro Sitzung**: Jede Support-Sitzung läuft auf eigenem
  Host. Die Oberfläche eines Kunden (die der Kunde verändern könnte) teilt sich
  so nie Cookies, Storage oder Service Worker mit der eines anderen Kunden.
  Das Relay setzt sein Cookie als `__Host-`-Cookie, entfernt
  `Domain=`-Attribute aus Cookies der Installation, lässt keine Service Worker
  zu und schickt beim Betreten `Clear-Site-Data: "cache", "storage"`.
- **Origin/CSRF**: Das Relay reicht den Host-Header unverändert durch. Die
  Installation prüft, dass er zur Sitzung passt; ihre Cross-Origin-Protection
  und die Origin-Prüfung der WebSockets arbeiten damit wie gewohnt.
- **Protokoll**: Jede Seite, jede Aktion, jeder gesperrte Versuch und jede
  Notiz steht im Audit-Log des Kunden als „Hersteller-Support (Name)“ und im
  Live-Protokoll der Freigabe. Bei „Ändern erlauben“ bekommt die Person, die
  freigegeben hat, zu jeder Änderung einen Hinweis im Eingang.
- **Relay-Logs** enthalten Ereignisse (Registrierung, Verbindung, Ende,
  abgelehnte Tokens) mit Codehinweis (`…KQ`), Installations-ID, E-Mail des
  Supports und IP – nie Tokens, Inhalte oder Header.
- **Grenzen im Relay**: Registrierungen 6 pro Minute und Adresse, Verbindungen
  10 pro Minute und Adresse, nach 10 Fehlversuchen (falsches Token, falscher
  Code, Wiederholung) 15 Minuten Sperre der Adresse, nach 5 Ablehnungen durch
  die Installation ist ein Code gesperrt, 50 Anfragen/s pro Sitzung,
  höchstens 1000 Installationen, Freigaben höchstens 7 Tage.

## Token-Format (für den Shop)

Kompaktes JWS (drei Base64url-Teile ohne Padding, durch `.` getrennt),
signiert mit **Ed25519** über `<header>.<payload>`.

Header (genau diese Felder):

```json
{"alg":"EdDSA","typ":"c10-support+jwt","kid":"<key id>"}
```

`kid` = die ersten 8 Bytes von SHA-256 über den 32-Byte-Public-Key, hex
(16 Zeichen). `con10er-relay keygen` gibt ihn aus.

Payload (genau diese Felder, keine weiteren – unbekannte Felder werden
abgelehnt):

| Claim | Pflicht | Inhalt |
|---|---|---|
| `iss` | ja | immer `con10er.com` |
| `aud` | ja | Hostname des Relays, z. B. `support.con10er.com` |
| `sub` | ja | E-Mail der Support-Person (reine Adresse, ≤ 254 Zeichen) |
| `name` | ja | Anzeigename, z. B. `Marc Backes` (1–100 Zeichen, keine Steuerzeichen) |
| `scope` | ja | `connect` (eine Person verbindet sich mit einem Code), `list` (Shop fragt Freigaben ab) oder `assist` (Hersteller-Assistent, siehe unten) |
| `code` | bei `connect` und `assist` | der Support-Code, wie der Support ihn eingegeben hat (Groß/klein, Leerzeichen und Bindestriche egal); bei `list` weglassen |
| `customer` | nein | Name des Kunden im Shop (≤ 120 Zeichen); erscheint in der Leiste „Fernsupport bei …“ |
| `ticket` | nein | Ticket-Referenz (≤ 64 Zeichen); steht im Audit-Log des Kunden |
| `iat` | ja | Ausstellungszeit (Unix-Sekunden) |
| `exp` | ja | Ablauf; `exp - iat` ≤ 300 s (bei `assist` ≤ 7 Tage + 10 min) |
| `jti` | ja | zufällige ID, 16–128 Zeichen, nie wiederverwenden |

Geprüft wird mit 30 s Uhrentoleranz. Jedes Token gilt genau einmal (auch
`list`-Tokens). Beispiel mit Go: `supportlink.Sign` in
`internal/supportlink/token.go`; zum Testen
`CON10ER_RELAY_SIGNING_KEY=ed25519-private:… con10er-relay sign -aud support.con10er.com -email marc@con10er.com -name "Marc Backes" -code C10-4827-KQ`.

### Schlüssel

- `con10er-relay keygen` erzeugt ein Paar:
  - `ed25519:<Base64 32 Bytes>` – öffentlich: Relay (`CON10ER_RELAY_SHOP_KEYS`)
    und Installationen (`CON10ER_SUPPORT_VENDOR_KEYS` bzw. eingebaut in
    `internal/supportlink/keys.go`, `DefaultVendorKeys`).
  - `ed25519-private:<Base64 32-Byte-Seed>` – nur der Shop, als Secret (z. B.
    im Tresor von con10er-prod). Nie ins Repository, nie ins Relay.
- Schlüsselwechsel: neuen öffentlichen Schlüssel zusätzlich eintragen (beide
  Listen nehmen mehrere, durch Komma getrennt), Shop umstellen, alten
  entfernen. Installationen bekommen eingebaute Schlüssel mit dem Update.
- Solange `DefaultVendorKeys` leer ist und `CON10ER_SUPPORT_VENDOR_KEYS` nicht
  gesetzt ist, zeigt die Installation „Fernsupport ist auf diesem Server nicht
  eingerichtet“.

## Relay-Endpunkte (für den Shop)

Alle auf dem Host des Relays (`support.con10er.com`).

### `POST /v1/vendor/connect`

`application/x-www-form-urlencoded`, Feld `token` (Scope `connect`). Antwort:
`303` auf `https://<sitzungshost>/.c10-relay/enter?n=<nonce>` (60 s gültig,
einmal), von dort `303` auf `/`. Fehler als kleine HTML-Seite: `403` (Token
ungültig, abgelaufen, schon benutzt, Installation lehnt ab), `404` (kein Code),
`429` (zu viele Versuche), `503` (kein Sitzungshost frei).

Der Shop baut dafür eine Seite mit einem Formular, das sich selbst abschickt –
so bleibt das Token aus URL, Verlauf und Referer.

### `GET /v1/grants` und `GET /v1/grants?code=C10-4827-KQ`

`Authorization: Bearer <token mit scope list>`. Antwort:

```json
{"grants": [{
  "code": "C10-4827-KQ",            // nur bei ?code=
  "installationId": "…",
  "name": "bl-server.example.de",   // Hostname der Installation
  "edition": "pro", "plan": "Pro monatlich", "version": "0.6.0",
  "mode": "read", "tenants": ["Standard"],
  "expiresAt": "2026-12-18T15:02:00Z", "grantedBy": "Jonas Lutz",
  "vendor": "Marc Backes",          // gebundene Person, sobald jemand verbunden war
  "registeredAt": "…",
  "status": "unused|connected|idle", "connected": ["Marc Backes"]
}]}
```

Ohne `code` listet das Relay alle Freigaben **ohne** Codes (für „Aktive
Freigaben“); mit `code` genau die eine (für „Freigabe suchen“). Den Kunden
ordnet der Shop über `installationId` seiner Lizenz zu.

### `GET /healthz`

`{"ok":true,"protocol":1}` – für Monitoring und für die Zeile
„Support-Verbindung“ der Installationen.

## Protokoll Installation ↔ Relay

- `GET /v1/installations/connect`, WebSocket (binär), Header
  `X-C10-Relay-Protocol: 1`. Darüber yamux; die Installation ist yamux-Client.
- Der **erste Stream** (von der Installation geöffnet) ist der Steuerkanal:
  JSON, eine Nachricht pro Zeile, höchstens 64 KiB.
  - Installation → Relay: `hello` (`protocol`, `grant`: installationId,
    name, edition, plan, version, mode, tenants, expiresAt, grantedBy,
    vendor), `vendor_accept`/`vendor_reject` (`id`, `session` bzw.
    `reason`/`error`), `vendor_end` (`session`, `reason`), `grant_update`.
  - Relay → Installation: `registered` (`code`), `vendor_connect` (`id`,
    `token`, `origin`, `ip`), `error`.
- Alle weiteren Streams öffnet das Relay: je ein HTTP/1.1-Verbindung für den
  Browser des Supports (auch WebSocket-Upgrades). Das Relay setzt
  `X-C10-Support-Session` (Geheimnis aus `vendor_accept`) und
  `X-C10-Support-Ip`; alle `X-C10-*`-Header aus dem Browser entfernt es.
- Bricht die Verbindung ab, verbindet sich die Installation neu (bis 1 min
  Pause) und bekommt einen **neuen Code**; laufende Support-Sitzungen enden.
- Startet die Installation neu, nimmt sie offene Freigaben wieder auf
  (neuer Code), Support-Sitzungen der alten Verbindung sind beendet.

## Betrieb auf con10er-prod

Image bauen: `make docker-relay VERSION=0.6.0` (Dockerfile.relay, distroless,
läuft als nonroot, lauscht auf 8080). Beispiel-Stack:
`deploy/relay/compose.yaml`.

Umgebung:

| Variable | Bedeutung |
|---|---|
| `CON10ER_RELAY_DOMAIN` | eigener Host, z. B. `support.con10er.com` (auch `aud` der Tokens) |
| `CON10ER_RELAY_SHOP_KEYS` | öffentliche Schlüssel des Shops (`ed25519:…`, mehrere mit Komma) |
| `CON10ER_RELAY_SESSION_POOL` | feste Sitzungshosts, z. B. `s1.support.con10er.com,…,s5.support.con10er.com` |
| `CON10ER_RELAY_SESSION_DOMAIN` | statt Pool: Sitzungshosts `<zufall>.<domain>` (Wildcard) |
| `CON10ER_RELAY_TRUSTED_PROXIES` | CIDRs, die `X-Forwarded-For` setzen dürfen (CON10ER Edge) |
| `CON10ER_RELAY_LISTEN` | Standard `:8080` |
| `CON10ER_RELAY_SCHEME`, `CON10ER_RELAY_PUBLIC_PORT` | nur für Entwicklung (`http`, Port) |
| `CON10ER_RELAY_MAX_INSTALLATIONS` | Standard 1000 |
| `CON10ER_RELAY_LOG_LEVEL`, `CON10ER_RELAY_LOG_FORMAT` | `info`/`json` |

Hinter **CON10ER Edge**:

1. DNS: `support.con10er.com` und die Sitzungshosts auf con10er-prod.
2. Edge kennt (Stand 0.6.0) nur exakte Hostnamen. Deshalb der **Pool**: je
   eine HTTP-Route mit TLS (HTTP-01) für `support.con10er.com` und
   `s1…s5.support.con10er.com` auf den Dienst `relay:8080`, „HTTP auf HTTPS
   umleiten“ an, keine Routen-Anmeldung, keine Größenbegrenzung, die
   WebSockets brauchen. Rate-Limit der Routen auf `-1` (kein Limit): Das
   Relay begrenzt Registrierungen und Verbindungen selbst pro Adresse und
   Sitzung (siehe oben). Statische Dateien zählen in Edge ohnehin nicht
   mehr; ältere Versionen zählten sie mit, und die Oberfläche einer Sitzung
   (über 150 Dateien beim ersten Laden) blieb mit dem Standard von 100
   Anfragen pro Minute leer. Fünf Hosts = fünf gleichzeitige Support-Sitzungen;
   mehr Hosts eintragen, wenn nötig. Mit einem Proxy, der Wildcard-Routen kann
   (oder sobald Edge es kann), stattdessen `*.support.con10er.com` mit
   Wildcard-Zertifikat und `CON10ER_RELAY_SESSION_DOMAIN`.
3. `CON10ER_RELAY_TRUSTED_PROXIES` auf das Netz setzen, aus dem Edge den
   Container erreicht (sonst zählen alle Anfragen als eine Adresse).
4. Timeouts: Edge muss lange WebSocket-Verbindungen halten (die Installation
   hält ihre Verbindung bis zu 7 Tage, yamux sendet alle 20 s Keepalives).
5. Monitoring: Uptime-Check auf `https://support.con10er.com/healthz`.

Der Relay-Container braucht keine Volumes und kein Secret außer den
öffentlichen Schlüsseln. Ein Neustart trennt alle Verbindungen; die
Installationen verbinden sich neu (neue Codes).

## Hersteller-Assistent (0.8.0)

Im Fernsupport hat die Support-Person die Seitenleiste des KI-Assistenten –
als **Assistent des Herstellers**: Modell, Anbieter-Schlüssel und Kosten sind
die des Herstellers. Der Schlüssel erreicht die Installation nie; sie schickt
jede Modellrunde an den Shop, der sie an den Anbieter weiterreicht. Die
Werkzeuge laufen weiter in der Installation.

**Rechte.** Der Assistent handelt als die Support-Person (`actingPrincipal`
mit `actingRemoteSupport`) mit genau den Rechten der Freigabe: Mandanten und
Umfang der Freigabe, höchstens `vendorPermissions`, geschnitten mit der Rolle
Assistent und begrenzt wie jeder Assistent („Was darf der Assistent höchstens?“ und
Not-Aus des Mandanten). Benutzer, Rollen und Server-Einstellungen sind
wie im übrigen Fernsupport nicht erreichbar. Den Tresor nutzt er wie die
Support-Person selbst: Werte bleiben verdeckt, mit „Ändern erlauben“ legt er
Einträge an und speichert Werte (`$generate`, `$step:N`), gelöscht wird nie.

- **Ändern erlauben:** Änderungen werden Pläne. Nur die Support-Person sieht
  und entscheidet sie (ohne Vier-Augen-Prinzip; das gilt für die eigenen Leute
  des Kunden). Die Anfrage gehört zur Ansicht (`approval_requests.view_session_id`);
  ausgeführt wird nur, solange diese Ansicht offen ist.
- **Nur ansehen:** Der Assistent liest und erklärt. Ein Plan wird nicht
  gespeichert, sondern als **Vorschlag** angezeigt, den niemand ausführen kann
  („Ändern anfragen“ schickt dem Kunden eine Notiz).

**Was der Kunde sieht.** Die Änderungen stehen im Live-Protokoll der Freigabe
und im Audit-Log wie jede andere Änderung des Fernsupports
(„Hersteller-Support (Name)“). Chat, Werkzeugaufrufe und Freigaben des
Assistenten stehen nicht im Audit-Log des Kunden und lösen keine
Benachrichtigung aus; die Änderungen tragen in `details` nur `assistant: true`
und `actingFor: remote_support` für die Nachvollziehbarkeit. Die Unterhaltungen
liegen nur im Speicher der Installation, solange die Verbindung besteht.

### Assist-Token

Der Shop signiert beim „Verbinden“ zusätzlich zum `connect`-Token ein Token mit
`scope: "assist"` – gleiches Format (`c10-support+jwt`, Ed25519, `iss`, `aud` =
Relay-Host, `sub`, `name`, `code`, optional `customer`, `ticket`, `iat`, `exp`,
`jti`). Unterschiede:

| | `connect` | `assist` |
|---|---|---|
| Lebensdauer | ≤ 5 min | ≤ 7 Tage + 10 min, **nie länger als die Freigabe** (`exp` = Ende der Freigabe) |
| Verwendung | einmal, beim Relay und der Installation | Bearer für jede Modellrunde beim Shop |
| `code` | Pflicht | Pflicht |

Das Formular des Shops schickt es als Feld `assist` mit an
`POST /v1/vendor/connect`; das Relay reicht es unverändert in `vendor_connect`
(Feld `assist`) an die Installation. Die Installation nimmt es nur, wenn
Signatur, `scope`, `aud` stimmen, `sub` und `code` denen des `connect`-Tokens
gleichen und `exp` nicht nach dem Ende der Freigabe liegt (30 s Toleranz).
Fehlt es oder passt es nicht, verbindet sich der Support trotzdem – nur ohne
Assistent (die Seitenleiste sagt es nur ihm). Ältere Relays ignorieren das
Feld; ältere Installationen ignorieren das Nachrichtenfeld.

### Endpunkte des Shops

Die Installation erreicht den Shop unter `CON10ER_VENDOR_SUPPORT_URL`
(Vorgabe `https://con10er.com`, dieselbe Adresse wie die Support-API).

`POST /api/remote-assist/v1/messages` – eine Modellrunde:

```http
Authorization: Bearer <assist token>
X-C10-Installation: <installationId>
Content-Type: application/json

{"system":"…","messages":[{"role":"user","content":[…]},…],"tools":[{"name":"…","description":"…","input_schema":{…}},…]}
```

`messages` und `tools` im Format der Messages-API (Inhaltsblöcke unverändert).
Modell und Ausgabelänge wählt der Shop. Antwort `200`:

```json
{"content":[{"type":"text","text":"…"},{"type":"tool_use","id":"…","name":"…","input":{}}],"stop_reason":"tool_use","usage":{"input_tokens":1234,"output_tokens":210}}
```

Fehler als `{"error":"<code>","message":"…"}`: `400` Kopf
`X-C10-Installation` oder Body ungültig · `401` Token ungültig, abgelaufen oder
Sitzung im Shop beendet · `403` Token gehört zu einer anderen Installation ·
`404` kein Anbieter im Shop eingerichtet · `413` Anfrage zu groß (> 4 MiB) ·
`429` Rate-Limit (`Retry-After`) · `502` der Anbieter hat nicht geantwortet.
Die Installation streamt nicht (der eingebaute Chat streamt auch nicht).

`POST /api/remote-assist/v1/end` – die Ansicht der Support-Person ist beendet
(gleiche Header, leerer Body, Antwort `204`). Best effort; der Shop schließt
Sitzungen ohne Ende spätestens mit Ablauf des Tokens selbst.

## Offene Punkte für den Shop

- Admin › Fernsupport: Code eingeben → `GET /v1/grants?code=…`; Liste
  „Aktive Freigaben“ → `GET /v1/grants`; „Verbinden“ → Seite mit
  selbstabschickendem Formular an `/v1/vendor/connect`; „Mitansehen“ ist im
  Relay nicht vorgesehen (eine Person pro Freigabe; eine zweite wird
  abgelehnt).
- Kundenzuordnung über `installationId` (Lizenz), Ticketnummer im Claim
  `ticket`, Kundenname im Claim `customer`.
- Admin-Protokoll im Shop: wer wann welches Token für welchen Code signiert hat.
- Privaten Schlüssel als Secret des Shops ablegen, öffentlichen Schlüssel in
  `DefaultVendorKeys` eintragen (Release) und ins Relay.
