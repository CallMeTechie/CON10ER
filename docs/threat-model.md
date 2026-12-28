# Threat-Model CON10ER

Stand: Version 0.1. Dieses Dokument beschreibt, was CON10ER schützt, wo Vertrauensgrenzen verlaufen, welche
Bedrohungen betrachtet wurden (gegliedert nach STRIDE) und welche Gegenmaßnahmen **im Code** umgesetzt sind. Am Ende
stehen verbleibende Risiken und bekannte Grenzen. Betreiberseitige Maßnahmen fasst die
[Härtungs-Checkliste](haertung.md) zusammen.

STRIDE: **S**poofing (Identität vortäuschen), **T**ampering (Manipulation), **R**epudiation (Abstreiten),
**I**nformation Disclosure (Preisgabe), **D**enial of Service, **E**levation of Privilege (Rechteausweitung).

## 1. Systemüberblick

```mermaid
flowchart LR
    B[Browser] -- "HTTPS (Proxy) / HTTP" --> S[con10er-server]
    API[API-Clients, Dienstkonten] -- "Bearer-Token" --> S
    S -- "Unix-Socket" --> DL[(Docker Engine lokal)]
    A[con10er-agent] -- "ausgehend: WSS, darin mTLS 1.3 + yamux" --> S
    A -- "Unix-Socket" --> DR[(Docker Engine entfernt)]
    S --> DB[(SQLite / PostgreSQL)]
    S -- "OIDC / LDAP" --> IDP[Identitätsanbieter]
    S -- "HTTPS / SSH" --> GIT[Git-Remotes]
    GH[Git-Hosts] -- "Webhook + HMAC" --> S
    S -- "HTTPS / SMTP" --> N[Benachrichtigungsziele]
    S -- "HTTPS" --> REG[Container-Registries]
    DR -. "restic-Container" .-> BK[Backup-Ziele]
    S -. "optional (M9)" .-> AI[KI-Modellanbieter]
```

## 2. Schützenswerte Werte (Assets)

| Asset | Warum kritisch | Ort |
|---|---|---|
| **Zugriff auf Docker-Engines** | Docker-Socket = Root auf dem Host; über CON10ER erreichbar für alle verwalteten Hosts | lokaler Socket, Agent-Tunnel |
| Hauptschlüssel | entschlüsselt alle gespeicherten Geheimnisse | `<DATA_DIR>/secret.key` bzw. `CON10ER_SECRET_KEY` |
| Private Schlüssel der internen CA | wer ihn hat, kann sich als Server oder Agent ausgeben | `<DATA_DIR>/pki/ca.key` |
| Gespeicherte Geheimnisse | Stack-Secrets, TOTP-Seeds, Git-Tokens/Deploy-Keys, Backup-Passwörter und S3-Schlüssel, Benachrichtigungs-URLs, OIDC-Client-Secrets, LDAP-Bind-Passwörter | Datenbank, AES-256-GCM |
| Zugangsdaten der Benutzer | Passwörter, Sitzungen, API-Tokens, Wiederherstellungscodes, Passkeys | Datenbank (nur Hashes bzw. öffentliche Schlüssel) |
| Audit-Log | Nachweis, wer was getan hat | Tabelle `audit_events` mit Hash-Kette, persönliche Daten getrennt in `audit_personal` |
| Integrations-Token für GateControl | legt in GateControl Routen und Gateways dieser Installation an, ändert und löscht sie | Setting `gatecontrol.connection`, AES-256-GCM |
| `gateway.env` der Gateways | Gateway-Token (`gc_gw_…`), im Modus tunnel WireGuard-Schlüssel: wer sie hat, gibt sich als Gateway des Hosts aus | `gateway_hosts.env_secret` (AES-256-GCM) und Volume `con10er-gateway-config` des Hosts |
| Terminal-Aufzeichnungen | enthalten Ein- und Ausgaben, ggf. Geheimnisse | `<DATA_DIR>/recordings` |
| Container-, Volume- und Backup-Daten | Daten der Anwendungen | Hosts, Backup-Ziele |
| Verfügbarkeit von CON10ER | Betrieb und Notfallzugang | Server-Prozess, Datenbank |

## 3. Akteure und Angreifer

- **Anonymer Angreifer im Netz** vor dem Server (Internet oder LAN).
- **Angemeldeter Benutzer** mit eingeschränkter Rolle, der mehr will (Rechteausweitung).
- **Übernommene Sitzung oder gestohlenes API-Token**.
- **Kompromittierter Agent-Host** (Root auf einem verwalteten Host).
- **Bösartige Inhalte**: Compose-Dateien und Repositories aus Git, Container-Logs, Dateien in Volumes,
  Antworten von Registries, Identitätsanbietern oder Webhook-Zielen.
- **Netzwerk-Angreifer** zwischen Komponenten (Proxy, Agent-Verbindung, Datenbank).
- **Böswilliger oder fehlerhafter Administrator** (begrenzt betrachtet: Administratoren sind vertrauenswürdig, ihr
  Handeln soll aber nachvollziehbar bleiben).
- **KI-Assistent** (M9) als Akteur, der durch Prompt-Injection gesteuert sein kann.

## 4. Vertrauensgrenzen

### 4.1 Browser ↔ Server

Der Browser ist nicht vertrauenswürdig; jede Anfrage wird serverseitig authentifiziert und autorisiert.

| STRIDE | Bedrohung | Gegenmaßnahme im Code |
|---|---|---|
| S | Passwort raten, Credential Stuffing | Argon2id (64 MiB, t=2), Mindestlänge 12 (`internal/auth/password.go`); Ratenbegrenzung pro IP (10, dann 1/6 s) und Kontosperre ab 5 Fehlversuchen mit exponentieller Dauer (`internal/auth/service.go`); gleiche Laufzeit für unbekannte Benutzer (Dummy-Hash) |
| S | Zweiten Faktor raten | Höchstens 5 Versuche je Anmeldung, Fehlversuche zählen zur Kontosperre, TOTP-Zeitschritte nur einmal verwendbar (`internal/auth/mfa.go`); Step-up-Bestätigung, Passwortänderung und TOTP-Abschaltung pro Konto ratenbegrenzt (`allowUser` in `internal/auth/service.go`, Test `TestSessionSecretChecksRateLimited`) |
| S | Sitzungsdiebstahl | Zufällige Tokens, nur SHA-256-Hash in der DB (`internal/auth/service.go`, `HashToken`); Cookie `HttpOnly`, `SameSite=Lax`, `Secure`, über HTTPS mit `__Host-` (`internal/server/cookies.go`); Leerlauf- und Maximaldauer; Passwortänderung beendet andere Sitzungen; Liste und Widerruf eigener Sitzungen |
| S | Sitzung ohne frischen Faktor für gefährliche Aktionen | Step-up innerhalb von 5 Minuten für Host-Terminal, Wiederherstellungscodes und Faktor-Verwaltung (`internal/server/mfa.go`, `internal/server/hostshell.go`) |
| T | CSRF | `http.CrossOriginProtection` auf allen `/api/v1`-Routen (`internal/server/server.go`); WebSocket-Handshakes prüfen die Origin (`coder/websocket`, `internal/server/logs_ws.go`, `terminal.go`, `hostshell.go`, `stats_ws.go`); Downloads verweigern `Sec-Fetch-Site: cross-site` (`internal/server/files_http.go`) |
| T | XSS, Clickjacking | SPA ohne Inline-Skripte mit CSP-Hashes (SvelteKit), `frame-ancestors 'none'`, `X-Frame-Options: DENY`, `nosniff`, CORP/COOP (`internal/server/middleware.go`); API-Antworten mit `default-src 'none'` |
| T | Downgrade auf HTTP | HSTS bei HTTPS-Anfragen (`internal/server/middleware.go`, Test `TestSecurityHeadersAndHSTS`) |
| T | Pfad-Manipulation im Datei-Browser | Normalisierung, kein `..` über die Wurzel, kein Schreiben über Symlinks (`internal/files/path.go`, `internal/files/write.go`) |
| R | Abstreiten von Aktionen | Audit-Log mit Hash-Kette über alle Einträge (`internal/store/audit.go`), Prüfung über `GET /api/v1/audit/verify`; Akteur, IP, Ergebnis je Aktion |
| I | Abfluss von Geheimnissen über die API | Geheimnisse werden nie zurückgegeben (`secretFields`/`secretSet`); `stack:secrets.read` getrennt; Fehlertexte ohne interne Details (`internal/server/server.go`); `Cache-Control: no-store` für die API |
| I | Benutzernamen erraten | Gleiche Antwort und Laufzeit für unbekannte Konten bei lokaler Anmeldung |
| D | Speicher erschöpfen durch große Anfragen | 4-MiB-Limit für API-Anfragen, eigene Limits für Datei-Schreiben und Uploads (`limitRequestBodies` in `internal/server/middleware.go`, Test `TestRequestBodyLimit`); `ReadHeaderTimeout` 10 s (`cmd/con10er-server/main.go`); Argon2-Berechnungen höchstens 4 gleichzeitig |
| E | Rechteausweitung über RBAC | Deny by default, Prüfung im Server je Anfrage (`internal/auth/rbac.go`, `internal/server/rbac.go`); Rollen, Bindungen und Tokens nur mit eigenen Berechtigungen vergebbar; `host:shell` nur je Umgebung; Kontoendpunkte nur mit Sitzung |
| E | Übernahme des Hosts über Container-Optionen | Warnungen bei `privileged`, Host-Namespaces, Socket-Mounts, `cap_add` (`internal/compose/compose.go`); optional harte Sperre im Agenten (`internal/agent/deny.go`) |

### 4.2 Server ↔ Agent (mTLS)

| STRIDE | Bedrohung | Gegenmaßnahme im Code |
|---|---|---|
| S | Fremder Agent meldet sich an | Registrierung nur mit Einmal-Token (15 min, nur Hash gespeichert) (`internal/server/hub.go`, `HandleEnroll`); danach Client-Zertifikat der internen CA, gegenseitige Prüfung mit TLS 1.3 innerhalb des WebSockets (`internal/tunnel/tunnel.go`, `internal/pki/pki.go`); nur das zuletzt ausgestellte Zertifikat einer Umgebung gilt |
| S | Falscher Server bei der Registrierung | Agent prüft den CA-Fingerabdruck (`CON10ER_CA_FINGERPRINT`, `internal/agent/agent.go`) |
| T/I | Proxy oder Netz liest bzw. verändert den Tunnel | Ende-zu-Ende-TLS 1.3 zwischen Server und Agent, unabhängig vom äußeren TLS |
| D | Registrierungs-Endpunkt fluten (ohne Login) | Ungültige Tokens werden serverweit gedrosselt, bevor sie Datenbank und Audit-Log erreichen (`enrollFailures` in `internal/server/hub.go`, Test `TestEnrollFailuresThrottled`); Anfrage auf 64 KiB begrenzt |
| E | Server (oder wer ihn übernimmt) nutzt den Agenten für beliebige Docker-Aufrufe | Allowlist der Docker-API im Agenten (Methode + Pfad; keine Plugins, kein `swarm init/join/leave/unlock`, kein Entfernen von Nodes; Swarm-Objekte seit M21 für Manager-Nodes, Secret-Werte liefert die Docker-API ohnehin nie zurück; `internal/agent/proxy.go`); optional Sperre privilegierter Container und Exec-Sitzungen, die auch Anlegen und Ändern von Swarm-Services sperrt, weil ein Service-Spec beliebige Host-Pfade einbinden kann (`internal/agent/deny.go`, `ServiceWrite`); Host-Terminal nur mit lokaler Freigabe am Agenten (`CON10ER_AGENT_HOST_SHELL`, `internal/agent/hostshell.go`) |
| E | Kompromittierter Agent greift den Server an | Agent kann nur Streams für Zertifikatserneuerung öffnen; Antworten werden mit Größenlimits gelesen (`internal/server/hub.go`); Agent-Infos sind nur Anzeige |

### 4.3 Server ↔ Docker-Socket

Der Server (lokale Umgebung) bzw. der Agent hat vollen Zugriff auf die Docker Engine – das ist der Zweck des Produkts.

| STRIDE | Bedrohung | Gegenmaßnahme im Code |
|---|---|---|
| E | Benutzer mit Container-Rechten wird Root auf dem Host | RBAC je Umgebung; Warnungen im Stack-Editor; `CON10ER_AGENT_DENY_PRIVILEGED` (`internal/agent/deny.go`). **Lokale Umgebung:** keine Sperre (siehe Restrisiken) |
| E | Ausbruch aus Hilfscontainern | Datei-Helfer ohne Netz, mit schreibgeschütztem Root-Dateisystem, Volume beim Lesen nur lesend (`internal/files/helper.go`); restic-Container ohne Capabilities außer den nötigen DAC-Rechten, `no-new-privileges` (`internal/backup/executor.go`) |
| T | Selbstschutz: CON10ER-eigene Container werden gestoppt oder gelöscht | Label `io.con10er.role`; Server-Container läuft als Nicht-Root mit schreibgeschütztem Root-Dateisystem (`Dockerfile`, `deploy/docker-compose.yml`) |
| I | Geheimnisse landen in Container-Konfiguration oder Logs | Stack-Secrets nur als Umgebungsvariablen des Compose-Prozesses, nie auf der Platte (`internal/compose/compose.go`); restic-Passwörter nur als Umgebung, nicht als Argument (`internal/backup/executor.go`); `container_exec`-Jobs ohne Umgebungsvariablen |

### 4.4 Identitätsanbieter (OIDC, LDAP/AD)

| STRIDE | Bedrohung | Gegenmaßnahme im Code |
|---|---|---|
| S | Gefälschte Anmeldung, Code-Injection, Replay | Authorization Code + PKCE (S256), Prüfung von Signatur, Issuer, Audience, Ablauf und `nonce`; `state` einmalig, 10 min, an das Cookie `con10er_oidc` gebunden (`internal/oidc/oidc.go`, `internal/server/idp_login.go`) |
| S | Kontoübernahme über gleiche E-Mail oder Benutzernamen | Zuordnung nur über Anbieter + externe ID; vorhandener Benutzername bricht ab (`username_taken`) (`internal/server/idp_login.go`) |
| E | Rechte über Gruppen erschleichen | Gruppenzuordnung nur durch Administratoren mit den vergebenen Rechten selbst; synchronisierte Einträge getrennt von lokalen (`internal/groupsync`, `internal/store/identity.go`) |
| I/E | SSRF über Discovery-/Token-URLs oder LDAP-Adresse | Netzsperre gegen private, Loopback- und Link-Local-Ziele, geprüft an der tatsächlich gewählten Adresse (`internal/netguard/netguard.go`, `CON10ER_IDP_ALLOW_*`) |
| I | Client-Secret/Bind-Passwort im Log | verschlüsselt gespeichert, nie zurückgegeben, im Log geschwärzt (`internal/oidc/oidc.go`, `LogValue`) |
| S | LDAP ohne Transportverschlüsselung | `ldaps://` oder StartTLS; Klartext und `insecureSkipVerify` nur als ausdrückliche Option (`internal/ldapauth/ldapauth.go`) |
| D | Ausfall des Anbieters sperrt alle aus | Lokale Konten bleiben immer nutzbar (Notfallzugang) |

### 4.5 Git-Remotes und Webhooks

| STRIDE | Bedrohung | Gegenmaßnahme im Code |
|---|---|---|
| S | Gefälschter Webhook löst Deploy aus | HMAC-SHA256 bzw. Token je Anbieter, Zeitstempel und Replay-Schutz (24 h), Ratenbegrenzung je Stack, 1 MiB (`internal/webhook/webhook.go`, `internal/server/git_hooks.go`); Deploy nur mit `autoDeploy`, sonst nur Abgleich des Entwurfs |
| T | Lokale Änderungen werden überschrieben | Abgleich verweigert bei Änderungen im Editor (`local_changes`), nur mit `force` (`internal/server/git.go`) |
| I/E | SSRF über Repository-URL; Token an fremden Host | Netzsperre (`CON10ER_GIT_ALLOW_PRIVATE`); Zugangsdaten zuweisen oder URL ändern nur mit globalem `git:manage` (`internal/server/git.go`) |
| S | Man-in-the-Middle bei SSH | Host-Schlüssel per `knownHosts` festlegbar (`internal/gitsync/gitsync.go`); **ohne Angabe wird jeder Schlüssel akzeptiert** (Restrisiko) |
| E | Bösartige Compose-Datei aus Git | Gleiche Prüfung und Warnungen wie im Editor; Rechte des Deployers gelten; Agent-Sperre für privilegierte Container |

### 4.6 Backup-Ziele

| STRIDE | Bedrohung | Gegenmaßnahme im Code |
|---|---|---|
| I | Zugangsdaten zu S3/B2/REST abfließen | verschlüsselt gespeichert, nie zurückgegeben; in Fehlermeldungen geschwärzt (`internal/restic/redact.go`) |
| I | Backup-Inhalte beim Anbieter lesbar | restic verschlüsselt Repositories clientseitig mit dem Repository-Passwort |
| I/E | SSRF über Backup-Ziel | Netzsperre auf dem Server (`CON10ER_BACKUP_ALLOW_*`); **nach bestem Bemühen**, da restic auf dem Docker-Host verbindet (Restrisiko) |
| T | Wiederherstellung überschreibt Produktivdaten | Standard ist ein neues Volume; Überschreiben nur mit `inPlace` + `confirm`, Recht `backup:restore`, Audit-Eintrag |
| E | Lokales Ziel greift auf Systemverzeichnisse zu | Systemverzeichnisse als Ziel gesperrt (`internal/server/backups.go`) |

### 4.7 Benachrichtigungsziele und Registries

| STRIDE | Bedrohung | Gegenmaßnahme im Code |
|---|---|---|
| I/E | SSRF (z. B. Cloud-Metadaten `169.254.169.254`) | Netzsperre für Benachrichtigungen und Registry-Abfragen (`internal/netguard/netguard.go`, `CON10ER_NOTIFY_*`, `CON10ER_REGISTRY_*`) |
| I | Webhook-URLs mit Token in Fehlertexten | URLs werden in Fehlern auf Schema und Host gekürzt, bekannte Geheimnisse ersetzt (`internal/notify/notify.go`) |
| S | Empfänger kann Absender nicht prüfen | Webhooks mit `secret` sind per HMAC signiert (`X-Con10er-Signature`) |
| D | Langsame Ziele blockieren den Server | Zustellung im Hintergrund mit begrenzter Parallelität und Zeitlimits (`internal/server/notifications.go`) |

### 4.8 KI-Modellanbieter (M9, optional)

Grundlage ist Konzept 4.12; umgesetzt in `internal/server/assistant*.go`, `internal/server/approvals.go`,
`internal/server/mcp.go`, `internal/mcp/` und `internal/assistant/`.

| STRIDE | Bedrohung | Gegenmaßnahme im Code |
|---|---|---|
| E | Prompt-Injection über gelesene Inhalte (Logs, Dateien, Commits) steuert Aktionen | Ändernde Werkzeuge legen eine Freigabe-Anfrage an; Menschen entscheiden (`internal/server/approvals.go`). Ausnahme nur im eingebauten Chat in der Stufe „Selbständig“, siehe die nächste Zeile; der Test `TestAutonomyClassification` verlangt für jedes ändernde Werkzeug eine Einordnung. Niemand gibt eigene Anfragen frei, Dienstkonten und API-Tokens entscheiden nie, „Kritisch“ braucht zwei verschiedene Personen. Zusammenfassung und Diff jedes Schritts erzeugt der Server, nicht das Modell |
| E | Eingeschleuste Anweisung (Log, Webseite, Compose-Datei) bringt den Assistenten in der Stufe `auto` zu Änderungen | Seit 0.14.0 laufen dort die meisten Änderungen ohne Freigabe (`autonomousTools` in `internal/server/assistant_autonomy.go`, Bedingung je Werkzeug, der Server entscheidet). Weiter mit Freigabe: Löschen, Zugänge, Benutzer, Rechte, Einstellungen, Host-Zugriff eines Containers (`compose.HostAccess`), Host-Ordner und Adressen, die der Mensch nicht getippt hat, vorhandene Secrets und DNS-Einträge. Als getippt zählen nur Nachrichten des Menschen, nie Werkzeug-Ergebnisse. **Restrisiko:** ein isolierter Container mit fremdem Image, ein Neustart oder Stopp; begrenzt durch Tageslimit, Audit, Not-Aus. Wer das nicht will, setzt die höchste Stufe auf „Immer fragen“ |
| E | Assistent-Token ändert per REST an der Freigabe vorbei | Tokens von Assistent-Konten dürfen über `/api/` nur lesen sowie Pläne anlegen oder zurückziehen (`assistantRESTAllowed` in `internal/server/auth_handlers.go`); Änderungen gehen nur als Plan mit Freigabe |
| E | Assistent hat mehr Rechte als der Benutzer | MCP nimmt nur Tokens von Dienstkonten an (`internal/server/mcp.go`); im Chat gilt die Schnittmenge aus Benutzerrechten und Rolle `assistant`; bei der Ausführung werden die Rechte des Anfragenden erneut geprüft und jeder Schritt läuft durch den normalen Handler. Es gibt keine Werkzeuge für Shell, Exec, Dateischreiben oder Secret-Werte (`internal/server/assistant_tools.go`) |
| I | Geheimnisse gehen an den Modellanbieter | Werkzeugausgaben werden um bekannte Secret-Werte bereinigt und begrenzt (`internal/assistant/redact.go`); Umgebungsvariablen von Containern werden geleert; der Anbieter-Schlüssel ist verschlüsselt gespeichert und wird nie ausgegeben |
| S | Fremde Webseite ruft `/mcp` mit dem Browser des Benutzers auf | `Origin`-Prüfung, nur Bearer-Tokens, keine Cookies |
| R | Unklar, was der Assistent getan hat | Audit mit Akteur-Typ `assistant`; jede Freigabe-Transition wird protokolliert, ausgeführte Schritte erneut über den jeweiligen Handler |
| D | Fehlverhalten im großen Stil, Überlastung | Not-Aus (`PUT /assistant/enabled`): `/mcp` antwortet 503, Chat gesperrt, Tokens von Assistenten-Dienstkonten erhalten überall 503, offene Anfragen werden abgebrochen, laufende Pläne stoppen vor dem nächsten Schritt; Ratenbegrenzung pro Token (`CON10ER_MCP_RATE_LIMIT`); höchstens 8 Modellaufrufe pro Chat-Nachricht |
| I | SSRF über die Anbieter-URL | Verbindungen über netguard; private Ziele nur mit `CON10ER_ASSISTANT_ALLOW_PRIVATE`/`…_ALLOW_HOSTS` |

Restrisiken: Der Not-Aus widerruft keine Tokens (Wiedereinschalten stellt den Dienst wieder her); die Stufen gelten
global, nicht pro Verbindung; MCP unterstützt kein OAuth.

Daten, die dem Modell gezeigt werden (z. B. Logs), verlassen bei externen Anbietern die eigene Infrastruktur;
Betreiber wählen den Anbieter (oder ein lokales Modell) bewusst.

### 4.10 DNS: eingebauter Server und DNS-Anbieter (M28)

Umgesetzt in `internal/dnsserver/` (autoritativer Server, TSIG, Ratenbegrenzung), `internal/dnscheck/`
(Live-Prüfungen), `internal/dnsprovider/` (APIs der Anbieter) und `internal/server/dns*.go`. Der DNS-Server lauscht
nur, solange eine Zone mit „CON10ER als DNS-Server“ existiert (`CON10ER_DNS_LISTEN`, Standard `:53`;
`CON10ER_DNS=off` schaltet ihn ab). Bibliothek: `github.com/miekg/dns` v1 (Fehlerbehebungen gepflegt); die Nachfolgerin
`codeberg.org/miekg/dns` verlangt in aktuellen Versionen Go 1.27 und hat noch keine stabile API.

| STRIDE | Bedrohung | Gegenmaßnahme im Code |
|---|---|---|
| D | Missbrauch als offener Resolver oder Verstärker (Amplification) | Keine Rekursion (RA=0); Fragen außerhalb eigener Zonen → REFUSED ohne Verweis; nur Klasse IN; ANY bekommt die minimale Antwort nach RFC 8482; UDP-Antworten höchstens 1232 Byte, größere mit TC=1 (Client wechselt auf TCP); Antwortratenbegrenzung pro /24 bzw. /56 mit „Slip“ (jede zweite gedrosselte Anfrage bekommt eine leere TC-Antwort) (`internal/dnsserver/ratelimit.go`) |
| D | Erschöpfung durch TCP-Verbindungen | höchstens 256 gleichzeitige TCP-Verbindungen, 100 Anfragen je Verbindung, Lese-/Schreib-Timeouts 5 s (`limitListener` in `internal/dnsserver/server.go`); fehlerhafte Pakete werden verworfen statt beantwortet |
| I | Zonendaten-Abzug per AXFR | Zonentransfer nur über TCP, nur von eingetragenen Adressen **und** (Standard) mit TSIG-Schlüssel `con10er-axfr.<zone>`; abgelehnte Versuche werden geloggt; die Abschlussprüfung testet, dass ein Transfer ohne Schlüssel verweigert wird |
| T | Fremde ändern Einträge per RFC 2136 | Dynamische Updates gibt es nicht: Der Server antwortet auf UPDATE mit NOTIMP, auch mit gültiger Signatur (Test `TestUpdatesRefused`). Einträge entstehen nur aus Routen, manuell über die API und als `_gatecontrol-challenge`-TXT für die Domainprüfung von GateControl |
| S | Gefälschte TSIG-Signaturen | nur HMAC-SHA256/384/512 (kein MD5/SHA-1), der Algorithmus muss zum Schlüssel passen, Vergleich in konstanter Zeit; Schlüssel 256 Bit, AES-GCM-verschlüsselt in der DB, nur auf ausdrückliche Anfrage mit `dns:manage` sichtbar (`dns.tsig.reveal`, nie für Assistent-Konten) |
| I | API-Tokens der DNS-Anbieter abgegriffen | verschlüsselt gespeichert (Zusatzdaten mit Zonen-ID), nie zurückgegeben, im Plan versiegelt; feste Endpunkte der Anbieter (kein frei wählbarer Host, kein SSRF); Tokens sollten auf eine Zone beschränkt sein; für OVH öffnet die Oberfläche die Seite zum Erstellen mit genau den fünf nötigen Rechten für eine Zone. Ein OVH-Dienstkonto gilt für alle Zonen seiner Richtlinie (IAM): Handbuch und Oberfläche nennen genau die fünf nötigen Aktionen, jede Zone hat ihre eigene verschlüsselte Kopie. Das Zugriffstoken (etwa 1 Stunde) liegt nur im Speicher, der Schlüssel dazu ist ein Hash; die Anmeldung folgt keiner Weiterleitung. Zonen auflisten und übernehmen braucht `dns:manage`. Beim Wechsel des Anbieters wird der alte Zugang gelöscht, er geht nie an einen anderen |
| T | DNS-01 über die Anbieter-API ändert fremde Einträge | CON10ER legt nur eigene TXT-Werte unter `_acme-challenge.<domain>` an und löscht genau diese; andere Werte unter dem Namen bleiben (`Add`/`Remove` in `internal/dnsprovider`). Die Domain muss in der Zone desselben Mandanten liegen (`internal/server/wildcard_provider.go`) |
| E | Assistent ändert DNS ohne Mensch | Zonen, Wildcard, Delegation und Löschen nur als Plan mit Freigabe; neue Einträge ohne Freigabe nur in der Stufe `auto`, für Namen, die der Mensch getippt hat, in Zonen mit `assistantNames`, nie über einen vorhandenen Eintrag; der Eintrag beim Registrar ist ein „DU“-Schritt, den CON10ER nur als erledigt markiert, wenn die Delegation bei den Nameservern der übergeordneten Zone sichtbar ist. Ob der Assistent in einer Zone selbständig neue Namen anlegen darf (`assistantNames`, Standard aus), stellt nur ein Mensch in seiner eigenen Sitzung ein: API-Tokens, Dienstkonten, geliehene Ansichten und der Assistent bekommen 403, die Werkzeuge kennen das Feld nicht, der Import einer Komplettsicherung setzt es zurück, jede Änderung steht im Audit-Log (Test `TestDNSAssistantNames`) |
| R | Unklar, wer DNS geändert hat | Audit für Zonen, Einträge, Token-Prüfung, Wildcard/Delegation per API, DynDNS und Schlüsselanzeige |
| T | Falsche Aussage „von außen erreichbar“ | Vor der Delegation heißt die Prüfung ausdrücklich „vom Server selbst über die öffentliche IP“; erst Testnamen, die öffentliche Resolver (1.1.1.1, 8.8.8.8) auflösen, gelten als Beweis; TCP wird mit einer absichtlich zu großen Antwort erzwungen |

Restrisiken: Keine DNSSEC-Signatur der eigenen Zonen. Die Ratenbegrenzung lebt im Prozess. Die Ermittlung der
öffentlichen IP vertraut den Antworten von Cloudflare/Google (Abfrage über UDP ohne Signatur). Mit nur einem
Nameserver ist die Zone bei einem Ausfall weg (Hinweis „Redundanz“ in der Oberfläche).

### 4.11 GateControl und Gateways (M25, M29)

Umgesetzt in `internal/gatecontrol/` (Client, Abbildung der Routen, Gateway-Container) und
`internal/server/gatecontrol.go`, `gateways.go`, `gateway_runtime.go`; Vertrag in `docs/gatecontrol-vertrag.md`.
GateControl ist optional. Ohne Verbindung gibt es keinen öffentlichen Eingang: Die Routen sind nur gespeichert.

Vertrauensgrenzen:
- **CON10ER → GateControl** (HTTPS, Integrations-API): Das Integrations-Token mit Scope `integration` bindet sich beim
  ersten `register` an genau diese Installation (`installation_id`). GateControl lässt es nur Routen und Gateways mit
  `managed_by = installation_id` sehen und ändern.
- **Gateway → GateControl** (HTTPS mit `gc_gw_…`-Token aus der `gateway.env`): Config-Pull, Herzschlag, Zertifikat.
- **GateControl → Gateway**: im Modus direct mTLS über die Gateway-CA von GateControl (Pflicht-Client-Zertifikat mit
  CN `gatecontrol`; der Schlüssel des Gateways verlässt den Container nie), im Modus tunnel über WireGuard, im Modus
  local im Docker-Netz `con10er-gc` auf derselben Maschine.
- **Gateway → Dienste**: nur in den Netzen, an die CON10ER es hängt (Host-Guard im Gateway); einzige Ausnahme ist die
  CON10ER-Oberfläche über `GC_ALLOW_TARGETS` (Vertrag §10.5).

| STRIDE | Bedrohung | Gegenmaßnahme im Code |
|---|---|---|
| I | Integrations-Token abgegriffen | AES-256-GCM mit eigenen Zusatzdaten im Setting, nie in Antworten, Logs oder Audit; nur `proxy:manage` global darf verbinden; das Token wirkt nur für diese Installation; Trennen löscht es |
| S | Fremder Server gibt sich als GateControl aus | nur `https` (http nur für Loopback in Tests), Systemzertifikate; `api_level` wird geprüft, bevor etwas gespeichert wird |
| I | `gateway.env` (Gateway-Token, WireGuard-Schlüssel) sichtbar | nie als Umgebungsvariable: CON10ER schreibt sie per Docker-Archive-API ins Volume (Modus 0600, Besitzer root bei tunnel, `node` sonst), in der DB verschlüsselt; Test prüft, dass `docker inspect` sie nicht zeigt |
| E | Gateway-Container als Sprungbrett auf den Host | kein Docker-Socket, kein Host-Netz, Root-Dateisystem nur lesbar, alle Capabilities entzogen (tunnel: nur `NET_ADMIN`, `SETUID`, `SETGID` und `/dev/net/tun`), `no-new-privileges`; im Modus direct genau ein veröffentlichter Port |
| S | Fremder verbindet sich auf den mTLS-Port (direct) | Pflicht-Client-Zertifikat der Gateway-CA; CON10ER zeigt zusätzlich die Firewall-Regel nur für die IPs von GateControl |
| T | Fremde Routen in GateControl überschrieben | deklarativer Abgleich nur der eigenen Routen; vorhandene Namen und Ports anderer melden einen Konflikt statt sie zu übernehmen |
| E | Assistent ändert GateControl ohne Mensch | Assistent-Konten bleiben über REST nur lesend (GET/HEAD und Pläne); Verbinden, Gateways, Routen und Abgleich nur als Plan mit Freigabe; das Integrations-Token trägt ein Mensch in einem DU-Schritt ein |
| R | Unklar, wer verbunden oder Gateways geändert hat | Audit `gatecontrol.connect/disconnect/sync`, `gateway.setup/update/pair/remove`, `proxy.route.*`, `proxy.certificate.retry`, `proxy.settings.update` |

Restrisiken: GateControl ist der einzige öffentliche Eingang (Ausfall = alle Domains weg). Wer GateControl selbst
kontrolliert, kann den Verkehr aller Routen lesen und umleiten. Die Gateway-Version legt CON10ER fest; bis zum ersten
Release ist sie per Tag gepinnt, noch nicht per Digest.

### 4.9 Server ↔ Datenbank und Datenverzeichnis

| STRIDE | Bedrohung | Gegenmaßnahme im Code |
|---|---|---|
| I | Datenbank-Diebstahl (Sicherung, Volume) | Passwörter, Tokens, Sitzungen, Wiederherstellungscodes nur als Hash; Geheimnisse AES-256-GCM mit Schlüssel außerhalb der DB möglich (`internal/secrets/secrets.go`); Datenverzeichnis mit Modus `0700`, Schlüsseldateien `0600` |
| I | Namen, E-Mail- und IP-Adressen im Audit-Log | Vom Server verdeckt; vollständig nur mit `audit:reveal`, jedes Aufdecken wird vorher protokolliert; nie für Assistent, Fernsupport und übernommene Ansichten; Filter bestätigt ohne das Recht keine Namen (`internal/server/audit_personal.go`) |
| T | Manipulation des Audit-Logs in der DB | Hash-Kette deckt Änderungen und Löschungen in der Mitte auf; persönliche Daten sind über ihren Abdruck geschützt, ihr Löschen ist erlaubt und wird gezählt (`internal/store/audit.go`); wer die DB vollständig kontrolliert, kann die Kette neu berechnen (Restrisiko) |
| T | Falsches Schema nach Downgrade | Start mit neuerem Schema wird verweigert (`ErrSchemaTooNew`, `internal/store/store.go`, Test `TestMigrateRefusesNewerSchema`); Migrationen je Schritt in einer Transaktion, PostgreSQL mit Advisory-Sperre |
| I | DSN mit Passwort im Log | Der DSN wird nicht geloggt; Konfigurationsfehler nennen nur den Variablennamen (`internal/config/config.go`) |

## 5. Querschnitt: Protokollierung von Geheimnissen

- Die Anfrage-Protokollierung enthält Methode, Pfad (ohne Query-String), Status, Dauer und Request-ID – keine
  Header, Cookies, Bodies oder Abfrage-Parameter (`internal/server/middleware.go`). OIDC-Codes und
  Download-Parameter erscheinen deshalb nicht im Log.
- Audit-Einträge für Dateien enthalten Pfad und Größe, nie den Inhalt.
- Einzige bewusste Ausnahme: Das **Setup-Token** wird geloggt, solange kein Benutzer existiert (sonst wäre die erste
  Einrichtung nicht möglich). Es wird ungültig, sobald der erste Administrator angelegt ist.

## 6. Verbleibende Risiken und bekannte Grenzen

1. **Docker-Zugriff ist Root-Zugriff.** Wer in CON10ER Container auf einem Host anlegen darf, kann dort ohne
   `CON10ER_AGENT_DENY_PRIVILEGED` Root werden. Für die **lokale Umgebung** (Socket im Server) gibt es diese Sperre
   nicht; wer die Trennung braucht, verwaltet auch den eigenen Host über einen Agenten oder vergibt Container-Rechte
   dort nur an Administratoren.
2. **Kompromittierter Server = alle Hosts kompromittiert.** Der Server hält die CA und spricht mit allen Agenten.
   Die Allowlist im Agenten begrenzt das nur auf die freigegebene Docker-API, die für eine Übernahme ausreicht.
3. **Kein zusätzliches CSRF-Token.** Der Schutz beruht auf `Sec-Fetch-Site`/`Origin` (Go `CrossOriginProtection`)
   und `SameSite=Lax`. Sehr alte Browser ohne diese Header sind nicht geschützt.
4. **Sitzungstoken werden bei Rechteänderungen nicht rotiert** (Rechte wirken sofort, das Token bleibt).
5. **Keine Body-Lesezeit-Begrenzung.** Wegen langer Uploads und WebSockets gibt es kein `ReadTimeout`; langsame
   Clients können Verbindungen offen halten. Ein Reverse-Proxy mit Verbindungslimits wird empfohlen.
6. **Ratenbegrenzungen leben im Prozess** und beginnen nach einem Neustart neu; die Kontosperre ist dagegen in der
   Datenbank gespeichert. Ratenbegrenzung pro IP hängt an korrekt gesetzten `CON10ER_TRUSTED_PROXIES`.
7. **LDAP:** Antwortzeiten für unbekannte Benutzer und falsche Passwörter sind nicht angeglichen.
8. **Git über SSH ohne `knownHosts`** akzeptiert jeden Host-Schlüssel.
9. **Netzsperre für Backup-Ziele** prüft nur die Namensauflösung des Servers; restic verbindet sich vom Docker-Host.
10. **Audit-Log** ist manipulationssicher gegen Teiländerungen, nicht gegen jemanden mit vollem Schreibzugriff auf
    die Datenbank, der die Kette neu berechnet. Externe Ablage (Log-Export) wird empfohlen.
11. **Terminal-Aufzeichnungen** sind unverschlüsselt im Datenverzeichnis gespeichert und können Geheimnisse
    enthalten.
12. **Agenten-Version** wird angezeigt, aber nicht auf Kompatibilität geprüft.
13. **Hauptschlüssel-Rotation** ist noch nicht vorgesehen.
14. **Keine Hochverfügbarkeit:** genau eine Server-Instanz je Datenbank.
15. **Externer Penetrationstest** steht vor kommerziellem Einsatz noch aus (Konzept, Abschnitt 9).
16. **E-Mail-Adressen sind je Server eindeutig und werden nicht nach Domain geprüft.** Administratoren eines Mandanten
    können ein Konto mit einer freien fremden Adresse anlegen; deren Inhaber braucht dann den Betreiber. Bestehende
    Konten lassen sich so nicht übernehmen.

## 7. Pflege

Dieses Dokument wird bei jeder Änderung an Vertrauensgrenzen, Authentifizierung, ausgehenden Verbindungen oder dem
Agent-Protokoll angepasst. Sicherheitsrelevante Tests stehen u. a. in `internal/server/hardening_test.go`,
`internal/server/api_test.go` (Cookies, Cross-Origin), `internal/server/mfa_test.go`, `internal/agent/deny_test.go`,
`internal/netguard/netguard_test.go`, `internal/webhook/webhook_test.go` und `internal/store/migrate_test.go`.
