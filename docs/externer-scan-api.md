# Externer Scan – API des Prüfdienstes (`con10er.external-scan/v1`)

Der **Externe Scan** (Scanner-Modul `external`) prüft die Domains eines Kunden von
außen. Eine selbst gehostete CON10ER-Installation kann sich nicht „von außen“ sehen;
darum schickt sie die Domains an den **Prüfdienst des Herstellers** (con10er.com,
gebaut im Shop-Repository) und speichert dessen Bericht. Dieses Dokument ist der
Vertrag zwischen beiden Seiten. Die Prüflogik liegt in `internal/extscan` (nur
Standardbibliothek, ohne Abhängigkeiten zum CON10ER-Server); der Prüfdienst übernimmt
das Paket (kopiert oder vendored), damit beide Seiten dieselben Befunde und Noten
liefern. `extscan.Checker.Run` erzeugt genau die Antwort unten.

## Endpunkt

```
POST <Endpoint>/scans
```

- `<Endpoint>` ist `CON10ER_EXTERNAL_SCAN_URL`, Standard `https://con10er.com/api/scan/external/v1`,
  also `POST https://con10er.com/api/scan/external/v1/scans`.
- Nur HTTPS. Antworten bis 4 MiB; CON10ER wartet bis zu 10 Minuten.

### Kopfzeilen

| Kopf | Inhalt |
|---|---|
| `Authorization` | `Bearer <Lizenzschlüssel der Installation>` – derselbe Schlüssel, mit dem die Support-API (`/api/support/…`) authentifiziert |
| `X-CON10ER-Installation` | Installations-ID (Fingerprint der Lizenzverwaltung), wie bei der Support-API |
| `X-CON10ER-Version` | Version von CON10ER, z. B. `0.10.0` |
| `Idempotency-Key` | zufällige ID je Anfrage (32 Hex-Zeichen); eine Wiederholung mit demselben Schlüssel darf nicht doppelt zählen |
| `Content-Type`, `Accept` | `application/json` |
| `User-Agent` | `con10er/<Version>` |

## Anfrage

```json
{
  "domains": ["shop.example.de", "status.example.de"],
  "ports": [21, 22, 23, 25, 80, 443, 2375, 2376, 3306, 5432, 6379, 8080, 8443, 9090, 9100, 27017],
  "verifyToken": "3f9c0a7d5e1b4c2a9d8e7f6a5b4c3d2e"
}
```

| Feld | Typ | Pflicht | Bedeutung |
|---|---|---|---|
| `domains` | string[] | ja | 1 bis 20 Host-Namen (klein, ohne Punkt am Ende, keine IP-Adressen, kein Port, keine Platzhalter) |
| `ports` | int[] | nein | TCP-Ports, höchstens 32, je 1–65535. Fehlt das Feld: die 16 Ports oben (`extscan.DefaultPorts`) |
| `verifyToken` | string | nein | Token dieser Installation für die TXT-Einträge `_con10er-verify.<domain>` (Wert `con10er-verify=<token>`) |

CON10ER schickt nur Domains, die es selbst verwaltet (Proxy-Hosts, Stack-Domains des
Mandanten) oder die per TXT-Eintrag bestätigt sind. Der Prüfdienst **soll** zusätzlich
selbst prüfen und eine Domain ablehnen, die er nicht als Ziel des Kunden erkennt:

1. TXT `_con10er-verify.<domain>` oder einer übergeordneten Domain (bis vor die TLD)
   enthält `con10er-verify=<verifyToken>` → erlaubt;
2. sonst nach eigener Regel (z. B. dieselbe Domain wurde für diese Installation schon
   einmal bestätigt, Ratenbegrenzung je Lizenz und Domain).

Eine abgelehnte Domain kommt als Ergebnis mit `error` zurück (keine Note), die anderen
werden geprüft.

## Antwort `200 OK`

```json
{
  "schemaVersion": "con10er.external-scan/v1",
  "scanner": { "mode": "remote", "location": "Frankfurt", "version": "1.4.0" },
  "results": [
    {
      "domain": "status.example.de",
      "addresses": ["203.0.113.48"],
      "checkedAt": "2026-12-20T07:15:02Z",
      "grade": "C",
      "reasons": [
        "B: Zertifikat läuft in 9 Tagen ab",
        "C: TLS 1.0 und TLS 1.1 noch aktiv",
        "C: Datenbank- oder Metrik-Port offen (9090)",
        "B: 3 von 6 Sicherheits-Headern fehlen"
      ],
      "tls": {
        "reachable": true,
        "versions": [
          { "version": "TLS 1.3", "supported": true },
          { "version": "TLS 1.2", "supported": true },
          { "version": "TLS 1.1", "supported": true },
          { "version": "TLS 1.0", "supported": true }
        ],
        "weakCiphers": ["TLS_ECDHE_RSA_WITH_AES_128_CBC_SHA"],
        "cipher": "TLS_AES_128_GCM_SHA256",
        "ocspStapled": false
      },
      "certificate": {
        "subject": "status.example.de",
        "issuer": "Let's Encrypt · R11",
        "sans": ["status.example.de"],
        "notBefore": "2026-09-30T07:00:00Z",
        "notAfter": "2026-12-29T07:00:00Z",
        "daysLeft": 9,
        "expired": false,
        "hostnameMatch": true,
        "chainValid": true,
        "selfSigned": false,
        "keyType": "ECDSA",
        "keyBits": 256,
        "signatureAlgorithm": "SHA256-RSA"
      },
      "ports": [
        { "port": 22, "service": "SSH", "open": true, "risk": "review", "note": "für alle offen" },
        { "port": 80, "service": "HTTP", "open": true, "risk": "ok" },
        { "port": 443, "service": "HTTPS", "open": true, "risk": "ok", "note": "erwartet" },
        { "port": 5432, "service": "PostgreSQL", "open": false },
        { "port": 9090, "service": "Prometheus", "open": true, "risk": "critical", "note": "Metriken ohne Anmeldung" }
      ],
      "headers": [
        { "name": "Strict-Transport-Security", "present": false, "ok": false, "note": "fehlt · erzwingt HTTPS" },
        { "name": "Content-Security-Policy", "present": false, "ok": false, "note": "fehlt · gegen fremdes Script" },
        { "name": "X-Content-Type-Options", "present": true, "ok": true, "value": "nosniff" },
        { "name": "X-Frame-Options", "present": true, "ok": true, "value": "DENY" },
        { "name": "Referrer-Policy", "present": false, "ok": false, "note": "fehlt · URLs werden weitergegeben" },
        { "name": "Permissions-Policy", "present": true, "ok": true, "value": "camera=()" }
      ],
      "redirect": { "httpReachable": true, "toHttps": true, "status": 301, "location": "https://status.example.de/" },
      "server": "nginx/1.18.0",
      "findings": [
        {
          "id": "ext-port-9090",
          "area": "ports",
          "severity": "critical",
          "title": "Port 9090 (Prometheus) offen",
          "why": "Prometheus gehört nicht ins Internet: Anmeldungen werden durchprobiert, Lücken direkt ausgenutzt.",
          "fix": "Den Port schließen (Port nur an 127.0.0.1 oder ein internes Netz binden) und über VPN/Tunnel zugreifen."
        }
      ]
    },
    {
      "domain": "fremd.example.com",
      "addresses": [],
      "checkedAt": "2026-12-20T07:15:02Z",
      "grade": "",
      "reasons": [],
      "ports": [],
      "headers": [],
      "findings": [],
      "error": "Die Domain ist für diese Installation nicht bestätigt"
    }
  ]
}
```

### Felder

**Antwort**

| Feld | Typ | Bedeutung |
|---|---|---|
| `schemaVersion` | string | immer `con10er.external-scan/v1`; eine andere Version lehnt CON10ER ab |
| `scanner.mode` | string | `remote` (Prüfdienst) – `local` nur bei Prüfungen vom CON10ER-Server selbst |
| `scanner.location` | string | Standort für die Anzeige („Geprüft von außen über den CON10ER-Prüfdienst (Frankfurt)“) |
| `scanner.version` | string | Version des Prüfdienstes (optional) |
| `results` | Report[] | ein Eintrag je angefragter Domain; Einträge für nicht angefragte Domains verwirft CON10ER |

**Report**

| Feld | Typ | Bedeutung |
|---|---|---|
| `domain` | string | die Domain wie angefragt |
| `addresses` | string[] | aufgelöste Adressen (A/AAAA); geprüft wird die erste |
| `checkedAt` | RFC 3339 | Zeit der Prüfung (UTC) |
| `grade` | string | `A+`, `A`, `B`, `C`, `D`, `F`; leer nur mit `error`. Fehlt sie, rechnet CON10ER sie nach dem Raster unten aus |
| `reasons` | string[] | jede zutreffende Stufe als `"<Note>: <Grund>"` |
| `tls` | object | fehlt nur mit `error` |
| `tls.reachable` | bool | Port 443 antwortet mit TLS (irgendeine Version) |
| `tls.versions` | object[] | TLS 1.3, 1.2, 1.1, 1.0 in dieser Reihenfolge mit `supported` |
| `tls.weakCiphers` | string[] | angenommene schwache Suites (Go-Namen), höchstens 12 |
| `tls.cipher` | string | ausgehandelte Suite der besten Version |
| `tls.ocspStapled` | bool | OCSP-Antwort im Handshake |
| `tls.error` | string | Grund, wenn nicht erreichbar |
| `certificate` | object | Blattzertifikat; fehlt ohne TLS |
| `certificate.daysLeft` | int | ganze Tage bis `notAfter` (negativ, wenn abgelaufen) |
| `certificate.chainValid` | bool | Kette gegen die System-Wurzeln gültig (bei abgelaufenem Zertifikat zum Zeitpunkt kurz vor Ablauf geprüft) |
| `certificate.hostnameMatch` | bool | Zertifikat gilt für die Domain |
| `certificate.keyType`, `keyBits` | string, int | `RSA`/`ECDSA`/`Ed25519` und Länge |
| `ports[]` | object[] | jeder angefragte Port: `port`, `service`, `open`; offene zusätzlich `risk` (`ok`, `review`, `high`, `critical`) und `note` |
| `headers[]` | object[] | die sechs Header in dieser Reihenfolge: `name`, `present`, `ok`, `value`, `note` |
| `redirect` | object | Antwort von `http://<domain>/` ohne Folgen von Umleitungen: `httpReachable`, `toHttps` (3xx mit `Location: https://…`), `status`, `location` |
| `server`, `poweredBy` | string | Werte von `Server` und `X-Powered-By` (oder `X-AspNet-Version`) |
| `findings[]` | object[] | Befunde, schwerste zuerst: `id`, `area` (`tls`, `certificate`, `ports`, `headers`, `http`), `severity` (`critical`, `high`, `medium`, `low`, `info`), `title`, `why`, `fix`. Fehlt die Liste, erzeugt CON10ER sie aus den Fakten |
| `error` | string | die Domain wurde nicht geprüft (kein DNS-Eintrag, nicht bestätigt …); dann keine Note |

### Risiko der Ports

| Port | Dienst | Risiko, wenn offen |
|---|---|---|
| 80, 443 | HTTP, HTTPS | `ok` |
| 22, 25, 8080, 8443, sonstige | SSH, SMTP, HTTP/HTTPS alternativ | `review` |
| 21, 23 | FTP, Telnet | `high` |
| 2375, 2376 | Docker-API | `critical` |
| 3306, 5432, 6379, 27017 | MySQL/MariaDB, PostgreSQL, Redis, MongoDB | `critical` |
| 9090, 9100 | Prometheus, node-exporter | `critical` |

### Raster der Note

Die schlechteste zutreffende Stufe gilt (`extscan.Grade`):

| Note | Bedingung |
|---|---|
| F | HTTPS nicht erreichbar · Zertifikat abgelaufen · gilt nicht für die Domain · nicht vertrauenswürdig · Port 2375 offen |
| D | nur TLS 1.0/1.1 · Port 2376 offen |
| C | TLS 1.0 oder 1.1 zusätzlich aktiv · ein Port mit Risiko `critical` (außer 2375/2376) offen · RSA unter 2048 Bit |
| B | schwache Cipher · keine Umleitung auf HTTPS · Zertifikat läuft in < 14 Tagen ab · Port mit Risiko `high` offen · ≥ 3 der 6 Header nicht `ok` |
| A | keine der Bedingungen |
| A+ | A und alle 6 Header `ok` und kein offener Port mit Risiko außer `ok` |

`Strict-Transport-Security` ist `ok` ab `max-age=15552000` (180 Tage);
`X-Frame-Options` ist auch mit `frame-ancestors` in der CSP `ok`; `Referrer-Policy`
`unsafe-url` ist nicht `ok`.

## Fehler

Fehler kommen mit einem Status ungleich 200 und diesem Körper:

```json
{ "error": { "code": "quota_empty", "message": "Das Kontingent für den Externen Scan ist aufgebraucht." } }
```

| Status | `code` | Bedeutung |
|---|---|---|
| 400 | `bad_request` | Anfrage ungültig (Domains, Ports) |
| 401 | `unauthorized` | Lizenzschlüssel fehlt oder ist unbekannt |
| 402 | `not_licensed` | Lizenz ohne Modul `scan_external` (weder Plan noch Add-on `con10er-scan-external`) |
| 402 | `quota_empty` | Kontingent des Herstellers aufgebraucht (falls der Dienst selbst zählt) |
| 403 | `installation_mismatch` | Installations-ID passt nicht zur Lizenz |
| 409 | `idempotency_conflict` | derselbe `Idempotency-Key` mit anderem Inhalt |
| 429 | `rate_limited` | zu viele Anfragen; `Retry-After` beachten |
| 5xx | – | vorübergehend; CON10ER markiert die Prüfungen als fehlgeschlagen |

CON10ER zeigt `message` beim Lauf an („Prüfdienst: … (402 quota_empty)“).

## Zählen und Abrechnung

CON10ER zählt jede **Domain-Prüfung** als einen Scan des Kontingents
`scan_external_quota` (Lizenz und Add-on `con10er-scan-external`, Schlüssel `CNSE-…`,
Paket 50 Prüfungen) – vor der Anfrage, über den Metering Gate wie bei allen
Scanner-Modulen. Der Prüfdienst muss nicht zählen; tut er es, nur je Domain mit
`grade` (nicht für Einträge mit `error`) und mit dem `Idempotency-Key` gegen
Wiederholungen.

## Sicherheit

- Der Prüfdienst prüft nur die angefragten Domains und nur die angefragten Ports –
  keine Bereichs-Scans, keine weiteren Ziele.
- Er speichert keine Antworten der Zielserver außer dem Bericht oben; keine Inhalte
  von Seiten.
- Verbindungen: je Port ein TCP-Verbindungsaufbau, je TLS-Version ein Handshake,
  höchstens 12 Handshakes für schwache Suites, ein `GET /` über HTTP und einer über
  HTTPS (Umleitungen nur auf demselben Host, höchstens 3).
- User-Agent der Prüfung: `CON10ER-ExternalScan/1`.

## Lokaler Runner

Mit „Von diesem Server aus (nicht von außen)“ ruft CON10ER `extscan.Local` auf – dieselbe
Prüfung ohne Prüfdienst, `scanner.mode` = `local`. Die Bestätigung der Domains gilt
genauso.
