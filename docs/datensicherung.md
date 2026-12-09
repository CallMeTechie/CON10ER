# Datensicherung von CON10ER selbst

Diese Seite beschreibt die Sicherung der CON10ER-Installation (Datenbank, Schlüssel, CA). Die Sicherung **der
verwalteten Container-Daten** mit restic ist eine Funktion von CON10ER und im [README](../README.md#backups)
beschrieben.

## Was gesichert werden muss

| Teil | Ort | Ohne Sicherung |
|---|---|---|
| Datenbank | SQLite: `<DATA_DIR>/con10er.db` (+ `-wal`, `-shm`); PostgreSQL: die Datenbank aus `CON10ER_DB_DSN` | Benutzer, Rollen, Stacks, Revisionen, Audit-Log, Jobs, Einstellungen gehen verloren. |
| **Hauptschlüssel** | `<DATA_DIR>/secret.key` oder der Wert von `CON10ER_SECRET_KEY` | Alle verschlüsselten Werte (Stack-Secrets, TOTP, Git-, Backup-, Benachrichtigungs- und IdP-Zugangsdaten) sind **unwiederbringlich** unlesbar. |
| Interne CA | `<DATA_DIR>/pki/ca.crt`, `ca.key` | Alle Agenten müssen neu registriert werden. |
| Terminal-Aufzeichnungen | `<DATA_DIR>/recordings/` | Aufzeichnungen fehlen (das Audit-Log verweist weiter auf sie). |

Nicht nötig: `work/`, `spool/`, `run/` im Datenverzeichnis (werden beim Start geleert).

**Schlüssel getrennt aufbewahren:** Datenbank und Hauptschlüssel zusammen ergeben alle Geheimnisse im Klartext. Den
Schlüssel daher nicht im selben Sicherungsziel wie die Datenbank ablegen, sondern z. B. in einem Passwort-Manager oder
Tresor. Wer `CON10ER_SECRET_KEY` setzt, hat den Schlüssel ohnehin außerhalb des Datenvolumes (Inhalt von
`secret.key` = Wert für `CON10ER_SECRET_KEY`).

Die Agenten haben ein eigenes Volume (`con10er-agent`) mit Schlüssel und Zertifikat. Es muss nicht gesichert werden:
Fehlt es, wird der Host neu registriert.

## SQLite

### Kalt (empfohlen, einfach)

Kurz anhalten, Volume als Archiv sichern, wieder starten. Der Ausfall dauert Sekunden; laufende Jobs werden beim
nächsten Start als fehlgeschlagen markiert.

```bash
docker stop con10er
docker run --rm -v con10er_data:/data:ro -v "$PWD":/backup busybox:1.37 \
  tar czf /backup/con10er-$(date +%Y%m%d-%H%M%S).tar.gz -C /data \
  --exclude=./work --exclude=./spool --exclude=./run .
docker start con10er
```

Der Volume-Name kann bei Compose ein Präfix tragen (`<projekt>_con10er_data`, siehe `docker volume ls`).

### Im laufenden Betrieb

SQLite läuft im WAL-Modus; eine einfache Dateikopie im Betrieb kann inkonsistent sein. Konsistent ist die
Online-Sicherung mit dem `sqlite3`-Programm auf dem Host (das Server-Image enthält keine Shell):

```bash
VOL=$(docker volume inspect -f '{{.Mountpoint}}' con10er_data)
sqlite3 "$VOL/con10er.db" ".backup '/srv/backup/con10er-$(date +%Y%m%d).db'"
cp -a "$VOL/pki" "$VOL/recordings" /srv/backup/
```

`secret.key` einmalig getrennt sichern (er ändert sich nicht).

### Wiederherstellen

```bash
docker stop con10er
docker run --rm -v con10er_data:/data -v "$PWD":/backup busybox:1.37 \
  sh -c 'rm -rf /data/* && tar xzf /backup/con10er-20261209-030000.tar.gz -C /data && chown -R 65532:65532 /data'
docker start con10er
```

Bei einer Online-Sicherung die Datei als `con10er.db` zurückkopieren, vorhandene `con10er.db-wal` und
`con10er.db-shm` vorher löschen. Der Server läuft als UID/GID `65532` (`nonroot`); die Dateien müssen ihm gehören.

## PostgreSQL

### Sichern

```bash
docker exec -t db pg_dump -U con10er -d con10er -Fc > con10er-$(date +%Y%m%d).dump
```

`pg_dump` ist im Betrieb konsistent. Zusätzlich das Datenvolume des Servers sichern (`secret.key`, `pki/`,
`recordings/`) wie oben beschrieben – eine kurze Unterbrechung ist dafür nicht nötig, weil diese Dateien sich im
Betrieb kaum ändern.

### Wiederherstellen

In eine **leere** Datenbank:

```bash
docker stop con10er
docker exec -i db dropdb -U con10er con10er
docker exec -i db createdb -U con10er -O con10er con10er
docker exec -i db pg_restore -U con10er -d con10er --no-owner < con10er-20261209.dump
docker start con10er
```

Danach das Datenvolume (mindestens `secret.key` und `pki/`) aus derselben Sicherung zurückspielen.

## Wiederherstellung prüfen

1. Server-Log: `database ready` mit `schema_version`, keine Fehler zu `secret key`.
2. Anmelden; ein Stack mit Secrets lässt sich öffnen (Secrets entschlüsselbar → richtiger Schlüssel).
3. Integrität des Audit-Logs prüfen (`GET /api/v1/audit/verify`): Die Hash-Kette muss vollständig sein.
4. Agenten verbinden sich wieder (gleiche CA).

## Sicherung vor einem Upgrade

Vor jedem Upgrade eine Sicherung anlegen; ein Downgrade ist nur über diese Sicherung möglich (siehe
[Upgrade](upgrade.md)). Die Sicherung muss vom **alten** Stand stammen: Nach dem Start der neuen Version ist das
Schema bereits migriert.

## Wechsel zwischen SQLite und PostgreSQL

Ein eingebautes Werkzeug zur Übertragung gibt es in 1.0 nicht. Die Schemas beider Datenbanken haben dieselben
Migrationsstände, eine Übertragung erfordert aber eigene Werkzeuge (z. B. `pgloader`) und ist nicht getestet.
