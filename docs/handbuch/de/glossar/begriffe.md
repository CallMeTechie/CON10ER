---
title: Glossar
summary: Die wichtigsten Begriffe rund um Container, Stacks, Backups und Sicherheit – kurz erklärt.
order: 10
related: [erste-schritte/ueberblick]
keywords: [glossar, begriffe, erklärung, was ist, bedeutung]
updated: 0.7.2
---

Kurze Erklärungen der Begriffe, die dir in CON10ER und in diesem Handbuch begegnen.

## Agent {#agent}

Kleines Programm von CON10ER, das auf einem weiteren Server läuft und ihn mit CON10ER verbindet. Es baut die Verbindung von sich aus auf, auf dem Server muss kein Port offen sein.

## Audit-Log {#audit-log}

Protokoll aller Aktionen mit Person, Zeit und Ergebnis. Eine Hash-Kette zeigt, ob Einträge nachträglich verändert wurden.

## Backup-Ziel {#backup-ziel}

Ort, an dem CON10ER Backups ablegt, etwa ein SFTP-Server, ein S3-Bucket oder ein Verzeichnis. Technisch ein restic-Repository.

## Bind-Mount {#bind-mount}

Ein Verzeichnis oder eine Datei des Hosts, die in einen Container eingebunden wird, etwa `./config:/config`.

## Compose {#compose}

Docker Compose beschreibt Anwendungen aus mehreren Containern in einer Datei, der `compose.yaml`. CON10ER nutzt Compose für Stacks.

## Container {#container}

Ein laufendes Programm mit allem, was es braucht, abgeschottet vom Rest des Systems. Entsteht aus einem Image.

## CVE {#cve}

Eindeutige Nummer einer bekannten Sicherheitslücke, etwa `CVE-2024-3094`. Schwachstellen-Scans melden Befunde mit ihrer CVE.

## CVSS {#cvss}

Bewertung der Schwere einer Sicherheitslücke von 0 bis 10 (Common Vulnerability Scoring System). Daraus ergibt sich der Schweregrad eines Befunds, etwa „Hoch“ ab 7,0. Mehr unter [So funktioniert ein Schwachstellen-Scan](hb:schwachstellen/funktionsweise#schweregrad).

## Deploy {#deploy}

Das Ausrollen eines Stacks: CON10ER schreibt die Dateien auf den Host und startet oder aktualisiert die Container. Jedes Deploy ergibt eine Revision.

## Dienst {#dienst}

Ein Eintrag unter `services:` in der `compose.yaml`, etwa `web` oder `db`. Aus jedem Dienst entstehen ein oder mehrere Container.

## Dienstkonto {#dienstkonto}

Ein Konto nur für Programme, etwa für Skripte oder KI-Assistenten. Es meldet sich mit API-Tokens an, nicht mit Passwort.

## Entwurf {#entwurf}

Die bearbeitbare Fassung eines Stacks. Änderungen am Entwurf wirken erst beim nächsten Deploy.

## Fingerprint {#fingerprint}

Kurze Prüfsumme eines Schlüssels oder Zertifikats. Vergleichst du ihn mit der Angabe des Anbieters, weißt du, dass du mit dem richtigen Server sprichst.

## Freigabe {#freigabe}

Zustimmung eines Menschen zu einem Plan des KI-Assistenten. Erst danach führt CON10ER die Änderung aus.

## GateControl {#gatecontrol}

Der öffentliche Eingang deiner Dienste. GateControl nimmt Anfragen aus dem Internet an, holt die Zertifikate und leitet über das Gateway des Hosts an den Container weiter. Optional; siehe [GateControl anbinden](hb:gatecontrol/anbinden).

## Gateway {#gateway}

Kleiner Container `con10er-gateway` auf einem Host. Er nimmt Anfragen von GateControl an und gibt sie an die Dienste im Projektnetz weiter. Wie GateControl ihn erreicht, legt der Modus fest: Tunnel, Direkt oder Lokal. Siehe [Gateway pro Host](hb:gatecontrol/gateway).

## Healthcheck {#healthcheck}

Ein Test, mit dem ein Container regelmäßig meldet, ob die Anwendung darin gesund ist.

## Host {#host}

Ein Server mit Docker (oder Podman), den CON10ER verwaltet. In der Oberfläche auch Umgebung genannt.

## HTTP-01 {#http-01}

Verfahren von Let’s Encrypt, um zu prüfen, dass dir eine Domain gehört: Es ruft eine Prüfadresse über Port 80 ab. GateControl holt so ein Zertifikat pro Hostname.

## Image {#image}

Die Vorlage, aus der Container entstehen, etwa `nginx:1.27`. Images liegen in Registries.

## Integrations-Token {#integrations-token}

Token aus GateControl mit dem Recht „CON10ER-Integration“. Damit verbindet sich CON10ER mit GateControl; es bindet sich an genau eine Installation.

## known_hosts {#known-hosts}

Liste der Server, deren Fingerprint du bestätigt hast. Schützt davor, dass sich ein fremder Server als Ziel ausgibt.

## Konflikt {#konflikt}

Ein Hostname oder TCP-Port, den es in GateControl schon gibt, etwa als manuelle Route. CON10ER legt die Route dann nicht an und zeigt den Konflikt. Siehe [Probleme und Konflikte](hb:gatecontrol/probleme#konflikt).

## MCP {#mcp}

Model Context Protocol: ein offener Standard, über den KI-Clients wie Claude Code Werkzeuge von Programmen wie CON10ER nutzen.

## mTLS {#mtls}

TLS, bei dem sich beide Seiten mit Zertifikaten ausweisen. Im Modus Direkt sprechen GateControl und das Gateway so miteinander.

## Not-Aus {#not-aus}

Sperrt den KI-Assistenten sofort, über alle Wege: Chat, MCP und API.

## OIDC {#oidc}

OpenID Connect: Standard für Single Sign-on. Benutzer melden sich bei einem zentralen Anbieter an, etwa Keycloak oder Entra ID.

## Passkey {#passkey}

Anmeldung ohne Passwort mit Fingerabdruck, Gesicht oder Sicherheitsschlüssel, nach dem Standard WebAuthn.

## Registry {#registry}

Ein Server, der Images bereitstellt, etwa Docker Hub oder `ghcr.io`.

## restic {#restic}

Das Backup-Programm, das CON10ER nutzt. Es verschlüsselt, dedupliziert und speichert Snapshots.

## Revision {#revision}

Gespeicherter Stand eines Stacks bei einem Deploy. Auf eine frühere Revision kannst du zurückrollen.

## Rolle {#rolle}

Eine Menge von Rechten, etwa Operator oder Betrachter. Rollenbindungen vergeben Rollen für alle Hosts oder einzelne Umgebungen.

## Routen-Login {#routen-login}

Anmeldung von GateControl vor einer Seite. In CON10ER schaltest du ihn pro Route ein; die Anmeldemethode stellst du in GateControl ein.

## SBOM {#sbom}

Stückliste eines Images (Software Bill of Materials): alle enthaltenen Pakete mit Version. Ein Schwachstellen-Scan erstellt sie und gleicht sie mit bekannten Lücken ab, siehe [So funktioniert ein Schwachstellen-Scan](hb:schwachstellen/funktionsweise#inventar).

## Secret {#secret}

Ein geheimer Wert wie ein Passwort, verschlüsselt gespeichert und beim Deploy als Variable übergeben.

## SFTP {#sftp}

Dateiübertragung über SSH. CON10ER nutzt es, um Backups verschlüsselt auf einen anderen Server zu schreiben.

## Snapshot {#snapshot}

Ein Stand eines Backups zu einem Zeitpunkt. Jeder Snapshot lässt sich einzeln wiederherstellen.

## Stack {#stack}

Eine Anwendung aus einem oder mehreren Containern, beschrieben in einer `compose.yaml`.

## Token {#token}

Ein langer, geheimer Schlüssel, mit dem sich Programme anmelden. Tokens von CON10ER beginnen mit `c10t_`.

## TOTP {#totp}

Sechsstellige Einmal-Codes aus einer Authenticator-App, als zweiter Faktor.

## Tunnel {#tunnel}

Modus des Gateways für Heimserver ohne öffentliche IPv4: Das Gateway baut selbst einen WireGuard-Tunnel zu GateControl auf, ohne Portfreigabe. Siehe [Heimserver ohne feste IP](hb:gatecontrol/heimserver).

## Volume {#volume}

Speicherbereich für Daten, den Docker verwaltet. Bleibt erhalten, wenn ein Container neu erstellt wird.

## Wartungsfenster {#wartungsfenster}

Zeitraum, in dem freigegebene Pläne des KI-Assistenten laufen dürfen, etwa sonntags nachts.

## Webhook {#webhook}

Ein Aufruf, mit dem ein Dienst einen anderen über ein Ereignis informiert, etwa GitHub CON10ER über einen Push.
