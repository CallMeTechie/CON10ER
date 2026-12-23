# Upgrade

## Grundsätze

- **Migrationen laufen automatisch beim Start.** Der Server prüft beim Start den Schemastand der Datenbank und spielt
  fehlende Migrationen in der richtigen Reihenfolge ein (`internal/store/store.go`, goose). Jede Migration läuft in
  einer eigenen Transaktion: Bricht ein Upgrade ab, steht die Datenbank auf dem letzten vollständigen Schritt, und der
  nächste Start macht dort weiter.
- **PostgreSQL:** Während der Migration hält der Server eine Advisory-Sperre. Starten versehentlich zwei Instanzen
  gleichzeitig, wartet die zweite (bis zu 5 Minuten), statt parallel zu migrieren.
- **Kein Downgrade.** Migrationen werden nur vorwärts ausgeführt. Startet eine ältere Version gegen eine Datenbank,
  die schon von einer neueren Version migriert wurde, verweigert sie den Start mit
  `database schema is newer than this release supports` – statt mit einem unbekannten Schema zu arbeiten. Zurück geht
  es nur über die Sicherung vom Stand **vor** dem Upgrade.
- **Sicherung vorher** ist daher Pflicht, siehe [Datensicherung](datensicherung.md).
- Versionen folgen [Semantic Versioning](https://semver.org/lang/de/): Patch-Versionen (`0.4.x`) enthalten nur
  Korrekturen. Vor 1.0 können Minor-Versionen (`0.x`) inkompatibel sein; ab 1.0 bringen Minor-Versionen nur neue
  Funktionen ohne Bruch. Was sich ändert, steht im
  [CHANGELOG](../CHANGELOG.md).

## Ablauf (Container)

1. **CHANGELOG lesen**, insbesondere Abschnitte „Geändert“ und „Entfernt“.
2. **Image prüfen** (optional, empfohlen): Signatur der neuen Version verifizieren, siehe
   [Release-Verifizierung](release-verifizierung.md).
3. **Sichern** (Datenbank und Datenvolume, siehe [Datensicherung](datensicherung.md)).
4. **Version setzen und neu starten:**

   ```bash
   cd /opt/con10er
   sed -i 's/^CON10ER_VERSION=.*/CON10ER_VERSION=0.4.1/' .env
   docker compose pull
   docker compose up -d
   ```

5. **Log prüfen:**

   ```bash
   docker logs con10er 2>&1 | grep -E 'migrating database|applied migration|database ready|error'
   ```

   Erwartet: `migrating database` mit `from_version`/`to_version`, je eine Zeile `applied migration` und
   `database ready` mit der neuen `schema_version`. Ohne neue Migrationen erscheint nur `database ready`.
6. **Gesundheit:** `docker inspect --format '{{.State.Health.Status}}' con10er` → `healthy`,
   `GET /api/v1/system/info` zeigt die neue Version.
7. **Agenten nachziehen:** auf jedem Host das Agent-Image derselben Version starten. Volume und Umgebungsvariablen
   bleiben, ein Enroll-Token ist nicht nötig:

   ```bash
   docker pull ghcr.io/callmetechie/con10er-agent:0.4.1
   docker rm -f con10er-agent
   docker run -d --name con10er-agent --restart unless-stopped \
     -v /var/run/docker.sock:/var/run/docker.sock \
     -v con10er-agent:/var/lib/con10er-agent \
     --read-only --security-opt no-new-privileges:true \
     ghcr.io/callmetechie/con10er-agent:0.4.1
   ```

   Die Agent-Version jedes Hosts liefert die API der Umgebungen (`agentVersion`) und das Audit-Log (`agent.connect`). Server und Agenten sollten dieselbe Version haben; eine
   Prüfung der Protokollversion gibt es noch nicht.

Registrierungsbefehle für neue Hosts nennen automatisch das Agent-Image der Serverversion; ein gesetztes `CON10ER_AGENT_IMAGE` muss beim Upgrade angepasst werden.

## Ablauf (systemd/Binary)

1. Sichern.
2. Neue Binaries und deren Signatur prüfen ([Release-Verifizierung](release-verifizierung.md)).
3. `systemctl stop con10er`, Binary ersetzen, `systemctl start con10er`, `journalctl -u con10er` wie oben prüfen.

## Umstellung des Audit-Logs (Migration 00083)

Persönliche Daten liegen ab dieser Migration getrennt vom Audit-Log. Vorhandene Einträge stellt der Server nach dem Start
im Hintergrund um; im Log stehen `converting the audit log` und am Ende `audit log converted`.

- **Dauer:** gemessen mit 1 Mio. Einträgen auf 4 Kernen rund 1,5 Minuten (SQLite) und 3 Minuten (PostgreSQL), Datenbank im
  Arbeitsspeicher; auf einer Festplatte dauert es länger. CON10ER ist dabei benutzbar.
- **Abbruch:** jederzeit möglich, der nächste Start macht weiter.
- **Platz:** SQLite schreibt die Datei am Ende neu (`VACUUM`) und braucht dafür bis zum Doppelten der Datenbankgröße. Fehlt der
  Platz, versucht es der Server stündlich wieder und meldet es im Log.
- **Alte Kette:** wird beim Umstellen geprüft. Ihr letzter Hash steht im Eintrag `audit.anchor`, das Ergebnis in `audit.convert`.
- **Zurück** geht es nur mit der Sicherung von vorher.

## Wenn etwas schiefgeht

| Meldung | Ursache und Lösung |
|---|---|
| `apply migrations: …` | Eine Migration ist fehlgeschlagen. Die Datenbank steht auf dem letzten erfolgreichen Schritt. Fehlermeldung sichern, Issue melden; zurück zur alten Version nur mit der Sicherung (die alte Version startet gegen ein teilmigriertes Schema nicht, wenn es neuer ist als sie). |
| `database schema is newer than this release supports` | Es läuft eine ältere Version als die, die die Datenbank zuletzt migriert hat. Neuere Version starten oder die Sicherung vom Stand vor dem Upgrade zurückspielen. |
| `secret key: …` | `secret.key` fehlt oder `CON10ER_SECRET_KEY` ist falsch. Den ursprünglichen Schlüssel wiederherstellen – ein neuer Schlüssel kann alte Geheimnisse nicht lesen. |
| Container `unhealthy` | `docker logs con10er` prüfen; `con10er-server -healthcheck` fragt `/healthz` auf der Adresse aus `CON10ER_LISTEN`. |

## Rückkehr zur vorherigen Version

1. Neue Version stoppen.
2. Datenbank und Datenvolume aus der Sicherung vor dem Upgrade wiederherstellen.
3. Alte Image-Version setzen und starten.

Änderungen, die nach dem Upgrade gemacht wurden, gehen dabei verloren.
