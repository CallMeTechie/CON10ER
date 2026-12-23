---
title: App installieren
summary: Formular ausfüllen, Vorschau lesen, installieren – Geheimnisse, Volumes, Domain und Backup-Richtlinie einer App-Installation.
order: 20
runtimes: [docker]
related: [app-vorlagen/katalog, app-vorlagen/aktualisieren, stacks/secrets-und-variablen, domains/projekt, backups/richtlinien]
open_in: /apps
open_in_label: Apps
keywords: [app installieren, installation, formular, geheimnisse, passwort erzeugen, volumes, bind-mount, domain, backup-richtlinie, vier-augen, entwurf]
updated: 0.4.0
questions: Wo finde ich das Admin-Passwort nach der Installation? | Kann ich eine App erst als Entwurf anlegen?
---

Ein Klick auf eine Kachel öffnet das Formular. Es entsteht aus den **Parametern der Vorlage**; rechts zeigt die **Vorschau** live, was CON10ER anlegen würde.

## Grunddaten {#grunddaten}

**Stack-Name** ist der Name des Compose-Projekts (Kleinbuchstaben, Ziffern, `-` und `_`). **Host** zeigt die Docker- und Podman-Hosts, auf denen du Stacks anlegen darfst. **Version** ist die Version der App, die die Vorlage festlegt.

## Werte und Ressourcen {#werte}

Unter **Werte** stehen die Einstellungen der App, etwa Zeitzone, Admin-Benutzer oder ein optionaler **Host-Port**. Leer gelassen veröffentlicht CON10ER den Port nicht – das ist richtig, wenn du die App über eine Domain erreichst. **Ressourcen** setzt Grenzen für RAM und CPU einzelner Dienste.

Die Werte landen als Variablen in der `.env` des Stacks, in einfachen Anführungszeichen. Compose übernimmt sie wörtlich: Ein Wert kann die `compose.yaml` nicht verändern. Zeilenumbrüche und einfache Anführungszeichen lehnt CON10ER ab.

## Erzeugte Geheimnisse {#geheimnisse}

Passwörter und Schlüssel erzeugt CON10ER selbst (Buchstaben und Ziffern, Länge aus der Vorlage) und speichert sie **verschlüsselt unter Secrets** des Stacks – nie in der `.env`. Ein Geheimnis mit dem Hinweis „wird nach der Installation einmal angezeigt“ (zum Beispiel das erste Admin-Passwort) zeigt CON10ER direkt nach der Installation **einmal** an. Später sieht es nur, wer das Recht `stack:secrets.read` hat, unter **Secrets** des Stacks.

## Volumes {#volumes}

Jedes Volume der Vorlage ist entweder ein **Volume** (von Docker verwaltet) oder ein **Bind-Mount** (ein Verzeichnis des Hosts, etwa der Eingangsordner des Scanners). Mit **ändern** wählst du statt des Volumes einen absoluten Pfad auf dem Host. Systempfade wie `/etc`, `/proc` oder der Docker-Socket sind nicht erlaubt.

In der **CON10ER Cloud** gibt es nur Volumes. Das Formular fragt dort weder nach Ordnern noch nach Host-Ports.

## Domain {#domain}

Die Vorlage sagt, welcher Dienst auf welchem Port öffentlich sein soll und welche Dienste nur intern bleiben. CON10ER schlägt `<stack>.<zone>` vor, wenn dein Mandant eine DNS-Zone hat, und zeigt den DNS-Stand. Den **Routen-Login** schlägt die Vorlage vor: Apps mit eigener Anmeldung und Apps für Handys (Nextcloud, Vaultwarden) laufen ohne. Apps, die beim ersten Öffnen jedem ihre Einrichtung zeigen oder mit einem bekannten Passwort starten (Gitea, WordPress, Immich, BookStack und andere), liegen bei einer öffentlichen Domain zuerst **immer hinter der CON10ER-Anmeldung**. Richte dein Konto ein und wähle dann auf der Seite des Stacks **Einrichtung fertig, für alle öffnen** oder **Geschützt lassen**. Ein freigegebener Host-Port ist davon nicht geschützt. Die Domain richtet CON10ER beim Installieren mit ein, genau wie unter [Domains pro Projekt](hb:domains/projekt). Ohne Domain bleibt das Feld leer.

## Backup {#backup}

Ist ein Backup-Ziel für den Host da, legt **Backup-Richtlinie anlegen** eine Richtlinie mit Zeitplan an: den ganzen Stack mit seinen Volumes, die Aufbewahrung aus der Vorlage (zum Beispiel 14 tägliche, 8 wöchentliche) und Hooks wie einen Datenbank-Dump per `pg_dump` vor dem Backup. Dafür brauchst du `backup:manage` und `job:manage`.

## Installieren oder Entwurf {#installieren}

**Installieren** legt den Stack an und deployt ihn über den normalen Weg: Es entsteht Revision 1, die Scan-Richtlinie gilt, und eine **Vier-Augen-Regel für Deploys** ebenfalls – dann ist der Stack angelegt und der Deploy wartet unter **Freigaben**. **Als Entwurf speichern** legt den Stack nur an; du deployst ihn später selbst.

## Mit dem Assistenten {#assistent}

Der Assistent kennt den Katalog (`app_catalog_list`, `app_get`), prüft eine Installation vorab (`app_install_preview`) und schlägt sie als Plan vor (`app_install`). Du siehst die Vorschau und gibst frei.
