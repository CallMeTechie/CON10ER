---
title: CON10ER selbst sichern
summary: Was du sichern musst, damit du CON10ER nach einem Ausfall wiederherstellen kannst – Datenbank, Hauptschlüssel und interne CA.
order: 60
related: [backups/con10er-datenbank, backups/wiederherstellen#datenbank, betrieb/update]
keywords: [sicherung, datensicherung, secret.key, hauptschlüssel, ca, datenvolume, disaster recovery, wiederherstellen]
updated: 0.2.0
---

Fällt dein Server aus, brauchst du drei Dinge, um CON10ER wiederherzustellen.

## Was gesichert werden muss {#was}

| Teil | Wo | Ohne Sicherung |
|---|---|---|
| Datenbank | `/data/con10er.db` oder deine PostgreSQL-Datenbank | Benutzer, Stacks, Revisionen, Audit-Log und Einstellungen sind weg |
| Hauptschlüssel | `/data/secret.key` oder `CON10ER_SECRET_KEY` | Secrets, Passwörter und Schlüssel in der Datenbank sind unlesbar |
| Interne CA | `/data/pki/` | Alle Agenten müssen neu registriert werden |

## Der einfache Weg {#einfach}

Sichere die Datenbank mit der eingebauten Quelle [CON10ER-Datenbank](hb:backups/con10er-datenbank) und bewahre `secret.key` getrennt in deinem Passwort-Manager auf. Die CA sicherst du einmalig mit, oder du registrierst die Agenten nach einem Totalausfall neu.

## Kalt sichern {#kalt}

Ohne Backup-Ziel geht es auch von Hand: Server kurz stoppen, das Datenvolume als Archiv sichern, wieder starten.

```bash Terminal
docker stop con10er
docker run --rm -v con10er_data:/data:ro -v "$PWD":/backup busybox:1.37 \
  tar czf /backup/con10er-$(date +%Y%m%d).tar.gz -C /data .
docker start con10er
```

> [!ACHTUNG]
> Datenbank und Hauptschlüssel zusammen ergeben alle Geheimnisse im Klartext. Lege sie nicht am selben Ort ab.
