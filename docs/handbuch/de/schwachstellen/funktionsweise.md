---
title: So funktioniert ein Schwachstellen-Scan
summary: Schritt für Schritt erklärt – vom Paketinventar über die Schwachstellen-Datenbanken bis zum Befund, mit Grenzen, Netzwerkzugriffen und einem Beispiel.
order: 5
runtimes: [docker]
related: [schwachstellen/scans, schwachstellen/scanner-wahl, schwachstellen/export, schwachstellen/ausnahmen]
open_in: /scans
open_in_label: Schwachstellen
keywords: [schwachstellen-scan, wie funktioniert, sbom, paketinventar, cve, cvss, nvd, osv, github advisory, grype db, trivy db, false positive, fehlalarm, behebbar, fixed in, backport, go binary, buildinfo]
updated: 0.7.2
questions: Wie findet ein Scanner Sicherheitslücken in einem Image? | Warum meldet der Scan eine Lücke, die gar nicht ausnutzbar ist? | Welche Server kontaktiert der Scanner? | Was bedeutet „behebbar“?
---

Ein Schwachstellen-Scan beantwortet eine einfache Frage: **Steckt in diesem Image Software, für die eine Sicherheitslücke bekannt ist?** Er schaut dabei nicht in den laufenden Container und probiert keine Angriffe aus. Er macht eine Inventur und vergleicht sie mit einer Liste bekannter Lücken – ähnlich wie eine Rückrufliste beim Auto: Hat dein Modell aus diesem Baujahr das bekannte Problem?

## Der Ablauf im Überblick {#ueberblick}

1. **Inventur:** Der Scanner listet alle Softwarepakete im Image auf, mit Name und Version.
2. **Datenbank:** Er lädt eine Datenbank bekannter Lücken (oder nutzt die bereits geladene).
3. **Abgleich:** Für jedes Paket prüft er, ob dessen Version in einem betroffenen Bereich liegt.
4. **Bewertung:** Jeder Treffer wird ein **Befund** mit Kennung (CVE, GHSA, GO-…), Schweregrad und – falls bekannt – der Version mit Korrektur.

CON10ER speichert die Befunde, zeigt sie unter **Schwachstellen** und kann sie [exportieren](hb:schwachstellen/export).

## Schritt 1: Die Inventur (SBOM) {#inventar}

Die Liste aller Pakete heißt **SBOM** (Software Bill of Materials, „Stückliste“). Der Scanner liest sie aus den Dateien des Images:

- **Betriebssystem-Pakete:** Die Paketdatenbank der Distribution, etwa `/var/lib/dpkg/status` bei Debian und Ubuntu, `/lib/apk/db/installed` bei Alpine oder die RPM-Datenbank bei Red Hat. Daraus stammen Pakete wie `openssl`, `libc6` oder `tzdata`.
- **Go-Programme:** Jedes Go-Binary trägt seine Bauinformationen in sich (*buildinfo*): die Go-Version, mit der es gebaut wurde (z. B. `go1.27.4`), und alle eingebauten Module mit Version (z. B. `golang.org/x/net v0.60.0`). Der Scanner findet sie auch in Programmen ohne Quelltext, etwa in `/usr/local/bin/docker-compose`.
- **JavaScript (npm):** `package.json` und `package-lock.json` in `node_modules`.
- **Python (pip):** Die Metadaten installierter Pakete (`*.dist-info`, `*.egg-info`) und Lockfiles.
- **Java, Ruby, Rust, .NET, PHP:** JAR-Dateien mit ihrer `pom.properties`, `Gemfile.lock`, `Cargo.lock`, `*.deps.json`, `composer.lock`.

> [!HINWEIS]
> Was nicht in der Stückliste steht, kann der Scanner nicht bewerten. Ein selbst kompiliertes C-Programm ohne Paketeintrag oder ein Go-Binary, dem die Bauinformationen entfernt wurden, ist für ihn unsichtbar.

## Schritt 2: Die Schwachstellen-Datenbanken {#datenbanken}

Öffentliche Quellen sammeln bekannte Lücken mit den betroffenen Versionen:

- **NVD** (National Vulnerability Database der USA): die CVE-Nummern mit Beschreibung und CVSS-Bewertung.
- **GitHub Security Advisories** (GHSA): Lücken in Bibliotheken von npm, PyPI, Go, Maven, RubyGems und anderen.
- **OSV** und die **Go-Schwachstellendatenbank** (Kennungen `GO-2026-…`): genaue Versionsbereiche für Go-Module und die Go-Standardbibliothek (`stdlib`).
- **Distributionen:** Debian, Ubuntu, Alpine, Red Hat und andere melden, in welcher Paketversion *ihres* Systems eine Lücke behoben ist – inklusive Backports.

**Grype** und **Trivy** bündeln diese Quellen jeweils zu einer eigenen, täglich neu gebauten Datenbank (*Grype DB* bzw. *Trivy DB*). Der Scanner lädt die Datenbank herunter, statt bei jedem Paket online nachzufragen. Deshalb verlässt die Stückliste deines Images den Host nicht.

## Schritt 3: Der Abgleich {#abgleich}

Für jedes Paket sucht der Scanner Einträge mit **gleichem Namen im gleichen Ökosystem** und prüft den **Versionsbereich**. Beispiel aus der Go-Datenbank:

| Eintrag | betroffen | behoben in |
|---|---|---|
| GO-2026-7037 (Standardbibliothek) | bis 1.26.11 und 1.27.0 bis 1.27.4 | 1.26.12, 1.27.5 |

Ein Binary mit `go1.27.4` liegt im betroffenen Bereich – Treffer. Eines mit `go1.26.12` nicht. Bei Betriebssystem-Paketen vergleicht der Scanner nach den Regeln der Distribution, damit `2.36-9+deb12u7` richtig gegen `2.36-9+deb12u10` sortiert wird.

## Schritt 4: Schweregrad {#schweregrad}

Der Schweregrad stammt meist aus dem **CVSS**-Wert (Common Vulnerability Scoring System, 0 bis 10) der Quelle:

| Schweregrad | CVSS | Bedeutung |
|---|---|---|
| Kritisch | 9,0–10 | oft aus der Ferne und ohne Anmeldung ausnutzbar |
| Hoch | 7,0–8,9 | ernsthaft, meist mit Einschränkungen |
| Mittel | 4,0–6,9 | ausnutzbar unter besonderen Bedingungen |
| Niedrig | 0,1–3,9 | geringe Auswirkung |
| Vernachlässigbar | – | von der Distribution als unbedeutend eingestuft |
| Unbekannt | – | noch nicht bewertet (z. B. ganz neue Meldungen oder reine Distributions-Hinweise) |

Distributionen bewerten manchmal anders als die NVD, weil eine Lücke in ihrer Bauweise weniger schwer wiegt. Grype und Trivy bevorzugen dann die Bewertung der Distribution.

## „Behebbar“ und „Behoben in“ {#behebbar}

**Behebbar** heißt: Es gibt eine Version, in der die Lücke korrigiert ist. Sie steht in der Spalte **Behoben in**. Stehen dort mehrere Versionen wie `1.26.12, 1.27.5`, gibt es die Korrektur für mehrere Release-Linien; die zur installierten Version passende genügt (für `go1.27.4` also `1.27.5`).

Ohne Eintrag gibt es (noch) keine Korrektur. Dann hilft nur, das Risiko zu bewerten, das Paket zu entfernen oder zu ersetzen – oder eine befristete [Ausnahme](hb:schwachstellen/ausnahmen) zu dokumentieren.

## Grenzen und Fehlalarme {#grenzen}

Ein Scan ist ein schneller, guter Überblick, aber kein Beweis:

- **Nur bekannte Lücken:** Was noch niemand gemeldet hat, findet kein Scanner.
- **Keine Laufzeitanalyse:** Der Scanner weiß nicht, ob dein Programm die betroffene Funktion überhaupt aufruft. Eine Lücke im HTML-Parser von `golang.org/x/net` ist für ein Programm, das nie HTML liest, kaum relevant – gemeldet wird sie trotzdem.
- **Statische und eingebettete Software:** Programme ohne Paketeintrag (selbst gebaut, per `curl` geladen, Go-Binaries ohne Bauinformationen) fehlen in der Stückliste.
- **Backports der Distributionen:** Debian oder Red Hat korrigieren Lücken oft in der *alten* Versionsnummer (`1.2.3-1+deb12u4`). Für Betriebssystem-Pakete kennen Grype und Trivy das; bei Software, die nur ihre Upstream-Version meldet, kann ein Befund trotz Korrektur auftauchen.
- **Unterschiedliche Datenbanken:** Grype und Trivy werten Quellen leicht unterschiedlich aus. Dass sie nicht genau dieselbe Liste liefern, ist normal.

> [!TIPP]
> Ein Befund, der in deinem Fall nicht ausnutzbar ist, ist ein *Fehlalarm* für dich, aber nicht für den Scanner. Dokumentiere die Begründung als [Ausnahme](hb:schwachstellen/ausnahmen) mit Ablaufdatum, statt ihn stillschweigend zu ignorieren.

## Was auf dem Host passiert {#auf-dem-host}

CON10ER startet den Scanner als **kurzlebigen Container** auf dem Host, auf dem das Image liegt (bei entfernten Hosts über den Agenten):

- Das Image wird **nicht übertragen**: Der Scanner liest es über den schreibgeschützt eingebundenen Docker-Socket direkt aus dem lokalen Docker.
- Die Scanner-Images sind fest eingestellt: `anchore/grype:v0.122.1` und `aquasec/trivy:0.77.0`. Fehlt eines, lädt der Host es beim ersten Scan.
- Die Datenbank liegt in einem **Cache-Volume** auf dem Host: `con10er-scan-cache-grype` bzw. `con10er-scan-cache-trivy`. Der **erste Scan** mit einem Scanner lädt sie herunter und dauert daher deutlich länger; danach geht es schnell. Plane je Scanner rund 2 GB Platz im Volume ein.
- Nach dem Scan wird der Container entfernt. Gespeichert werden nur die Befunde in CON10ER.
- Pro Host läuft immer nur ein Scan gleichzeitig, weil sich die Scans den Cache teilen.

## Welche Server der Scanner kontaktiert {#netzwerk}

Der Scanner-Container braucht ausgehend HTTPS (Port 443) zu diesen Adressen:

| Scanner | Wofür | Adresse |
|---|---|---|
| Grype | Datenbank-Liste und Download | `grype.anchore.io` |
| Trivy | Datenbank (Standard) | `mirror.gcr.io` (Artefakt `aquasec/trivy-db`) |
| Trivy | Ausweichquelle der Datenbank | `ghcr.io` (`aquasecurity/trivy-db`) |
| beide | Scanner-Image beim ersten Mal | Docker Hub (`registry-1.docker.io`) |

Grype prüft bei jedem Scan, ob es eine neuere Datenbank gibt; Trivy erst, wenn seine Datenbank als veraltet gilt (in der Regel nach einem Tag). Scheitert die Prüfung, scannt Grype mit der vorhandenen Datenbank weiter. CON10ER schaltet die Prüfung auf neue Grype-Versionen ab.

> [!ACHTUNG]
> Läuft ein Agent mit `CON10ER_AGENT_DENY_PRIVILEGED=true`, lehnt er Container mit Docker-Socket ab – Scans sind auf diesem Host dann nicht möglich. Ohne Internetzugang auf dem Host schlägt der erste Scan fehl, weil die Datenbank fehlt.

## Beispiel: ein Befund in einem Go-Binary {#beispiel}

Der Scan von `ghcr.io/callmetechie/con10er:0.7.1` mit Grype ergab unter anderem diese Zeile:

| Schweregrad | Schwachstelle | Paket | Installiert | Behoben in |
|---|---|---|---|---|
| Hoch | GO-2026-7051 | `stdlib` (go-module), in `/usr/local/bin/docker-compose` | `go1.27.4` | `1.27.5` |

So liest du sie:

1. **Paket `stdlib`, Typ go-module:** Gemeint ist die Go-Standardbibliothek, die in jedes Go-Programm einkompiliert wird.
2. **Ort `/usr/local/bin/docker-compose`:** Das betroffene Programm ist Docker Compose im Image, nicht CON10ER selbst. Die Version `go1.27.4` hat der Scanner aus den Bauinformationen des Binarys gelesen.
3. **Behoben in `1.27.5`:** Ein mit Go 1.27.5 (oder 1.26.12) gebautes Binary ist nicht betroffen.
4. **Was tun:** Das Programm mit gepatchtem Go neu bauen – bei eigenem Code mit `toolchain go1.27.5` in `go.mod` bzw. dem Build-Image `golang:1.27.5` – oder, bei fremder Software, auf eine Version aktualisieren, die damit gebaut ist. Danach das Image neu bauen und erneut scannen.

Im selben Scan meldete Grype `golang.org/x/net` in zwei Versionen: `v0.60.0` in Docker Compose und `v0.63.0` im CON10ER-Server. Jedes Go-Binary bringt seine eigenen Module mit; deshalb kann dasselbe Paket mehrmals mit verschiedenen Versionen auftauchen. Die Spalte **Ort** zeigt, welches Programm du anfassen musst.

> [!TIPP]
> Der [Markdown-Export](hb:schwachstellen/export#ki) fasst solche Befunde pro Paket zusammen und schlägt den passenden Befehl vor, etwa `go get golang.org/x/net@v0.64.0`.
