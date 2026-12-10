---
title: Probleme lösen
summary: Was tun, wenn ein Backup fehlschlägt, der Host-Schlüssel eines SFTP-Ziels sich ändert oder das Ziel voll ist.
order: 60
runtimes: [docker]
related: [backups/ziele, backups/richtlinien, betrieb/benachrichtigungen]
open_in: /backups
open_in_label: Backups
keywords: [fehler, fehlgeschlagen, host-schlüssel geändert, fingerprint, voll, gesperrt, lock, passwort falsch, offline]
updated: 0.2.0
---

Fehlgeschlagene Sicherungen siehst du auf der Backups-Seite und im Dashboard. Mit **Job ansehen** öffnest du das Protokoll mit der genauen Meldung.

## Host-Schlüssel hat sich geändert {#host-schluessel-geaendert}

Meldet ein SFTP-Ziel einen geänderten Host-Schlüssel, bricht jede Verbindung ab. CON10ER zeigt am Ziel **Host-Schlüssel hat sich geändert**.

1. Öffne das Ziel und klicke auf **Fingerprint vergleichen** bzw. **Erneut abrufen**.
2. Vergleiche den neuen Fingerprint mit der Angabe deines Anbieters.
3. Übernimm ihn nur, wenn der Anbieter die Änderung bestätigt, etwa nach einem angekündigten Umzug.

> [!ACHTUNG]
> Ein unerwartet geänderter Schlüssel kann bedeuten, dass sich jemand als dein Ziel ausgibt. Dann nicht übernehmen.

## Typische Meldungen {#meldungen}

| Meldung | Was hilft |
|---|---|
| Host offline | Der Host der Richtlinie ist nicht verbunden. Die Sicherung wird übersprungen; prüfe den Agenten. |
| Passwort falsch | Das restic-Passwort am Ziel stimmt nicht mit dem Repository überein. |
| Repository gesperrt | Eine andere Sicherung läuft noch oder wurde hart abgebrochen. Warte, bis sie fertig ist, und starte erneut. |
| Ziel voll | Aufbewahrung verkürzen, mit „prune“ Speicher freigeben oder das Ziel vergrößern. |
| Vorher-Hook fehlgeschlagen | Der Befehl im Container ist gescheitert. Das Protokoll zeigt seine Ausgabe. |

## Benachrichtigt werden {#benachrichtigung}

Lege eine Regel für die Ereignisse `backup.failed` und `backup.succeeded` an, dann erfährst du sofort davon, siehe [Benachrichtigungen](hb:betrieb/benachrichtigungen).
