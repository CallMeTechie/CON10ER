---
title: Zugangsdaten für Registries
summary: Hinterlege Zugangsdaten für private Registries. CON10ER nutzt sie für Pulls auf den Hosts, für Scans und für die Update-Prüfung.
order: 40
runtimes: [docker]
related: [container/images, schwachstellen/scans, hosts/labels, tresor/ueberblick]
open_in: /settings/tenant/tresor?art=registry
open_in_label: Tresor › Registry
keywords: [registry, private registry, ghcr, docker hub, harbor, zugangsdaten, token, pull, ca, login]
updated: 0.5.0
---

Ohne Zugangsdaten lädt CON10ER Images öffentlich und anonym. Für private Registries wie `ghcr.io`, ein eigenes Harbor oder ein Docker-Hub-Konto mit höheren Limits hinterlegst du Zugangsdaten.

## Registry hinzufügen {#hinzufuegen}

Seit 0.5.0 liegen Registry-Zugangsdaten im **Tresor** des Mandanten (Einstellungen › Mandant); **Einstellungen › Server › Registries** verweist nur noch dorthin.

1. Öffne **Einstellungen › Mandant › Tresor**, klicke auf **Eintrag anlegen** und wähle **Registry-Zugang**. [In CON10ER öffnen: Tresor](app:/settings/tenant/tresor?art=registry)
2. Trag die **Registry** ein, ohne `https://`, optional mit Port oder Pfad.
3. Gib **Benutzername** und **Passwort oder Token** ein. Ein Token mit Leserechten genügt.
4. Wähle unter **Registry-Nutzung**, wofür sie gelten: **Für Image-Pulls** und/oder **Für Schwachstellen-Scans**.
5. Speichere und prüf die Anmeldung auf der Seite des Eintrags mit **… › Anmeldung testen**.

## Geltungsbereich {#geltung}

Zugangsdaten gelten für die Hosts des Mandanten, dem der Eintrag gehört. Unter **Gilt für Hosts mit Labels** beschränkst du sie auf Hosts mit bestimmten Labels. Leer heißt alle Hosts des Mandanten. Für ein Image gilt der längste passende Registry-Host, etwa `ghcr.io/firma` vor `ghcr.io`.

## So werden sie verwendet {#verwendung}

- **Pull:** Der Server gibt die Zugangsdaten nur für diesen einen Pull an den Host weiter. Auf dem Host wird nichts gespeichert.
- **Scan:** Grype bzw. Trivy bekommen sie als Umgebungsvariable des kurzlebigen Scan-Containers.
- **Eigene CA:** gilt für Test, Update-Prüfung und Tag-Vorschläge des Servers. Der Docker-Daemon der Hosts braucht sie zusätzlich unter `/etc/docker/certs.d`.

Verwalten darf, wer `vault:manage` hat. Werte sind verschlüsselt und werden nie wieder angezeigt; jede Nutzung steht im Nutzungsprotokoll des Eintrags.
