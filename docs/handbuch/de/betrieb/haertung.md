---
title: Härtung
summary: Die wichtigsten Punkte, damit CON10ER sicher läuft – Netz, Konten, Geheimnisse und Überwachung.
order: 90
related: [betrieb/reverse-proxy, zugriff/zwei-faktor, betrieb/sicherung]
keywords: [härtung, sicherheit, checkliste, absichern, best practice]
updated: 0.2.0
---

CON10ER steuert Docker und hat damit Root-Rechte auf deinen Hosts. Diese Liste hilft dir, es gut abzusichern.

## Netz {#netz}

- CON10ER läuft hinter einem Reverse-Proxy mit HTTPS; Port 8080 ist nur für den Proxy erreichbar.
- Die Oberfläche ist nicht unnötig öffentlich: lieber über VPN oder mit IP-Freigabe am Proxy.
- Bis der erste Administrator angelegt ist, ist der Server nicht öffentlich erreichbar.

## Konten {#konten}

- Jeder Administrator hat einen zweiten Faktor; die serverweite 2FA-Pflicht ist an.
- Ein lokales Administratorkonto bleibt als Notfallzugang.
- Rollen nach dem Prinzip der geringsten Rechte; Tokens mit Ablaufdatum.

## Hosts und Agenten {#hosts}

- Agenten mit `CON10ER_AGENT_DENY_PRIVILEGED=true`, wo keine privilegierten Container gebraucht werden.
- Das Host-Terminal nur, wo es wirklich nötig ist.
- Der Docker-Socket ist nirgends ungeschützt per TCP freigegeben.

## Geheimnisse und Betrieb {#betrieb}

- `secret.key` getrennt von den Datenbank-Sicherungen aufbewahren.
- Secrets statt Klartext in Compose-Dateien.
- Benachrichtigungen für `auth.lockout`, `agent.disconnected`, `backup.failed` und `job.failed`.
- Updates zeitnah einspielen und die Wiederherstellung einmal üben.

Die ausführliche Checkliste steht in [docs/haertung.md](https://github.com/CallMeTechie/CON10ER/blob/main/docs/haertung.md).
