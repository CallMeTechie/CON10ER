---
title: Zugangsdaten für Registries
summary: Hinterlege Zugangsdaten für private Registries. CON10ER nutzt sie für Pulls auf den Hosts, für Scans und für die Update-Prüfung.
order: 40
runtimes: [docker]
related: [container/images, schwachstellen/scans, hosts/labels]
open_in: /settings?tab=registries
open_in_label: Einstellungen › Registries
keywords: [registry, private registry, ghcr, docker hub, harbor, zugangsdaten, token, pull, ca, login]
updated: 0.2.0
---

Ohne Zugangsdaten lädt CON10ER Images öffentlich und anonym. Für private Registries wie `ghcr.io`, ein eigenes Harbor oder ein Docker-Hub-Konto mit höheren Limits hinterlegst du Zugangsdaten.

## Registry hinzufügen {#hinzufuegen}

1. Öffne **Einstellungen › Registries** und klicke auf **Registry hinzufügen**. [In CON10ER öffnen: Registries](app:/settings?tab=registries)
2. Trag den **Registry-Host** ein, ohne `https://`, optional mit Port.
3. Gib **Benutzer** und **Token oder Passwort** ein. Ein Token mit Leserechten genügt.
4. Wähle, wofür sie gelten: **Image-Pulls auf den Hosts** und/oder **Schwachstellen-Scans**.
5. Klicke auf **Speichern und testen**.

## Geltungsbereich {#geltung}

Unter **Gilt für Umgebungen** beschränkst du die Zugangsdaten auf Hosts mit bestimmten Labels. Leer heißt alle Umgebungen. Für ein Image gilt der längste passende Registry-Host, etwa `ghcr.io/firma` vor `ghcr.io`.

## So werden sie verwendet {#verwendung}

- **Pull:** Der Server gibt die Zugangsdaten nur für diesen einen Pull an den Host weiter. Auf dem Host wird nichts gespeichert.
- **Scan:** Grype bzw. Trivy bekommen sie als Umgebungsvariable des kurzlebigen Scan-Containers.
- **Eigene CA:** gilt für Test, Update-Prüfung und Tag-Vorschläge des Servers. Der Docker-Daemon der Hosts braucht sie zusätzlich unter `/etc/docker/certs.d`.

Verwalten darf, wer `registry:manage` hat. Secrets sind verschlüsselt und werden nie wieder angezeigt.
