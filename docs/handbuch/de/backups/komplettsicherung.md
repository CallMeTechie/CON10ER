---
title: Komplettsicherung & Umzug
summary: Einen ganzen Mandanten oder den ganzen Server in einer verschlüsselten Datei sichern, mit Vorschau wieder einspielen und so auf einen neuen Server umziehen.
order: 55
runtimes: [docker]
related: [backups/grundlagen, backups/ziele, backups/wiederherstellen, lizenz/eintragen]
open_in: /backups?tab=complete
open_in_label: Backups › Komplettsicherung
keywords: [komplettsicherung, umzug, server umziehen, c10backup, export, import, wiederherstellungscode, passphrase, sicherungsschlüssel, teilsicherung, server-sicherung, rückgängig]
updated: 0.7.0
questions: Wie ziehe ich CON10ER auf einen neuen Server um? | Was mache ich, wenn ich die Passphrase vergessen habe? | Was steht in einer Komplettsicherung?
---

Eine **Komplettsicherung** ist eine einzige Datei mit der Endung `.c10backup`. Sie enthält alles, was einen Mandanten ausmacht: Stacks mit ihren Einstellungen, Domains und Routen, Tresor, Benutzer, Rollen und Gruppen, Benachrichtigungen, Zeitpläne, Backup-Richtlinien und -Ziele, Apps, Wartungsfenster und Freigaben. Die **Server-Sicherung** enthält zusätzlich alle Mandanten und die Server-Einstellungen. Mit beiden Dateien stellst du einen Stand wieder her oder ziehst auf einen neuen Server um.

Du findest sie unter **Backups › Komplettsicherung**. Die Server-Sicherung steht unter [Einstellungen › Server › Server-Sicherung](app:/settings/server/backup) und ist nur für Betreiber.

## Was in der Datei steht {#inhalt}

| Teil | In der Datei | Hinweis |
| --- | --- | --- |
| Stacks, Compose, Umgebungen, Git-Anbindung | ja | |
| Daten der Volumes | wählbar | „Im Ziel lassen“ (nur Verweise auf Snapshots eurer Richtlinien) oder „Daten einschließen“ |
| Domains, Routen, DNS-Zonen | ja | |
| Tresor | ja | Werte bleiben verschlüsselt und werden nie angezeigt |
| Benutzer, Rollen, Gruppen | ja | mit Passwort-Hash, 2FA und Passkeys; dein eigenes Konto wird beim Import nie überschrieben |
| Benachrichtigungen, Zeitpläne, Richtlinien, Ziele | ja | |
| Audit-Log | wählbar | |
| Lizenz | nein | auf dem neuen Server neu aktivieren, siehe [Umzug](#umzug) |
| Zertifikate | nein | der neue Server stellt sie neu aus, sobald die Domains auf ihn zeigen |
| API-Tokens und Dienstkonten | nein | neu anlegen |

Der Kopf der Datei ist lesbar, ohne Namen: Art, Version, Datum, Fingerabdruck des Schlüssels und die Prüfsummen. Alles andere ist verschlüsselt (AES-256-GCM, jeder Teil mit eigenem Schlüssel) und signiert. Eine veränderte oder abgeschnittene Datei erkennt CON10ER beim Öffnen.

## Sicherungsschlüssel und Wiederherstellungscode {#schluessel}

Damit CON10ER nachts sichern kann, ohne deine Passphrase zu kennen, richtest du einmal einen **Sicherungsschlüssel** ein:

1. Öffne **Backups › Komplettsicherung** und klicke auf **Schlüssel einrichten**.
2. Wähle eine Passphrase (mindestens vier Wörter oder 16 Zeichen).
3. CON10ER zeigt einmalig einen **Wiederherstellungscode** wie `KRNT-6SEX-…`. Drucke ihn aus oder schreibe ihn ab und bestätige.

Der Server verschlüsselt mit dem öffentlichen Teil des Schlüssels. Den geheimen Teil öffnet nur deine Passphrase oder der Wiederherstellungscode. Der **Fingerabdruck** (`c10k1-…`) steht in jeder Datei; vergleiche ihn beim Import mit deinem Ausdruck.

> [!ACHTUNG]
> Ohne Passphrase und ohne Wiederherstellungscode lässt sich keine Datei mehr öffnen – auch nicht vom Hersteller. Bewahre beides außerhalb des Servers auf.

**Passphrase vergessen?** Öffne die Datei mit dem Wiederherstellungscode und lege danach unter **Passphrase ändern** eine neue fest. **Code verloren?** Erzeuge unter **Neu ausdrucken** einen neuen; der alte gilt dann nicht mehr. Für eine einzelne Datei kannst du statt des Schlüssels auch eine **eigene Passphrase** nur für diese Datei wählen.

## Sichern {#sichern}

1. Klicke auf **Jetzt sichern**.
2. Wähle **Daten im Ziel lassen** (wenige MB, die Volumes kommen aus den Snapshots eurer Richtlinien) oder **Daten einschließen** (alles in der Datei).
3. Wähle die Verschlüsselung: Sicherungsschlüssel oder eigene Passphrase.
4. Wähle, wohin: auf ein Backup-Ziel, herunterladen oder beides.
5. Klicke auf **Sicherung erstellen**. CON10ER prüft die fertige Datei sofort (Prüfsummen und Signatur).

Mit **Teilsicherung** wählst du einzelne Stacks. Was sie zum Laufen brauchen – Tresor-Einträge, Domains, Zeitpläne, Richtlinien, Alarme – nimmt CON10ER automatisch mit.

## Automatisch sichern {#zeitplan}

Unter **Komplettsicherung › Zeitplan** stellst du ein, wie oft (täglich oder wöchentlich), um welche Uhrzeit und wie viele Dateien CON10ER behält (letzte Dateien plus eine pro Monat). Läuft ein Wartungsfenster, wartet die Sicherung bis danach.

- **Jeden Sonntag** prüft CON10ER die neueste Datei im Ziel ohne Schlüssel: herunterladen, Prüfsummen, Signatur, alle Teile vollständig.
- Die **Probe-Wiederherstellung** mit Passphrase entschlüsselt eine Datei und rechnet einen Probelauf gegen den heutigen Stand, ohne etwas zu ändern.

Schlägt eine Sicherung oder Prüfung fehl, bekommen die Admins des Mandanten eine Meldung im Eingang und über ihre Benachrichtigungen.

## Einspielen mit Vorschau {#import}

1. Klicke auf **Importieren** und wähle die Datei (bis 5 GB direkt hochladen, größere Dateien aus einem Backup-Ziel öffnen). Je Mandant bleiben drei Dateien offen; eine weitere schließt die älteste. Hochgeladene Dateien mit mehr als 128 MiB Konfiguration (Daten zählen nicht) spielt nur der Betreiber ein.
2. **Entsperren:** Passphrase oder Wiederherstellungscode eingeben.
3. **Vorschau:** CON10ER vergleicht die Datei mit dem heutigen Stand und zeigt je Eintrag *neu*, *ersetzen*, *unverändert* oder *Konflikt*. Wähle den Modus:
   - **Nur fehlende** legt an, was fehlt, und lässt Bestehendes stehen.
   - **Ersetzen** stellt den Stand der Datei her.
   - **Als Kopie neu anlegen** legt alles unter neuem Namen an, zum Beispiel `nextcloud-kopie`.
4. **Konflikte entscheiden**, etwa eine Domain, die hier inzwischen ein anderer Stack nutzt. Solange ein Konflikt offen ist, lässt sich nicht einspielen.
5. **Zuordnungen** prüfen: Hosts und Backup-Ziele der Datei auf die dieses Servers.
6. Klicke auf **Einspielen**. Vorher legt CON10ER einen **Sicherungspunkt** an.

Einträge, die es nur hier gibt, bleiben stehen. Willst du sie entfernen, hake das ausdrücklich an. Der Bericht zeigt, was angelegt, ersetzt und gelöst wurde, wer Bescheid bekommt und welche DNS-Einträge noch auf den alten Server zeigen. Mit **Bericht (PDF)** druckst du ihn.

> [!TIPP]
> **Rückgängig machen** spielt den Sicherungspunkt 7 Tage lang mit einem Klick zurück. Was seitdem geändert wurde, geht dabei verloren.

Eine Datei aus einer **neueren CON10ER-Version** lehnt der Import ab: „Bitte zuerst CON10ER aktualisieren“. Aktualisiere dann zuerst den Server.

## Auf einen neuen Server umziehen {#umzug}

1. **Alter Server:** Unter **Einstellungen › Server › Server-Sicherung** auf **Jetzt sichern** klicken und die Datei herunterladen (oder in ein Ziel legen, das der neue Server erreicht). Passphrase oder Wiederherstellungscode bereithalten.
2. **Lizenz freigeben:** Die Lizenz steht nicht in der Sicherung. Gib sie auf dem alten Server frei, siehe [Lizenz umziehen](hb:lizenz/eintragen#umzug).
3. **Neuer Server:** CON10ER installieren und im Browser öffnen. Auf der Seite der Ersteinrichtung **Aus Sicherung wiederherstellen** wählen.
4. Das **Setup-Token** aus dem Server-Log eintragen, die Datei wählen und mit Passphrase oder Wiederherstellungscode entsperren.
5. Prüfen, was sich ändert (neue IP-Adresse, Zertifikate, Lizenz, Hosts), dann **Wiederherstellen starten**. Alle Mandanten, Benutzer und Einstellungen kommen zurück; du meldest dich mit deinem bisherigen Konto an.
6. **DNS umstellen:** Der Bericht listet jede Domain mit der Adresse, auf die sie gerade zeigt. Setze die A- und AAAA-Einträge auf den neuen Server. Sobald eine Domain auf ihn zeigt, stellt CON10ER ihr Zertifikat neu aus.
7. **Lizenz** unter [Einstellungen › Server › Lizenz](app:/settings/server/license) neu eintragen.
8. **Weitere Hosts:** Für jeden Agenten zeigt der Bericht einen fertigen Befehl, mit dem er sich mit dem neuen Server verbindet.

> [!TIPP]
> Lass den alten Server laufen, bis auf dem neuen alles grün ist. Erst dann stellst du die DNS-Einträge um – so gibt es keine Ausfallzeit.

## Rechte und Protokoll {#rechte}

Sichern braucht das Recht `backup:full-export`, Einspielen `backup:full-import`. Nimmst du das Audit-Log mit auf, brauchst du zusätzlich `audit:reveal`, denn die Datei enthält alle Namen und Adressen daraus. Mandanten-Admins sichern und importieren nur ihren eigenen Mandanten; die Server-Sicherung bleibt dem Betreiber vorbehalten. Jede Sicherung, jeder Download, jeder Import und jedes Rückgängigmachen steht im Audit-Log.

**Einspielen darf nie mehr, als du selbst darfst.** `backup:full-import` öffnet den Import. Für jeden Eintrag prüft CON10ER zusätzlich das Recht, mit dem du ihn von Hand anlegen würdest, zum Beispiel `vault:manage` für den Tresor oder `user:manage` für Benutzer, und prüft die Werte wie in der Oberfläche. Benutzer, Rollen und Gruppen mit mehr Rechten, als du hast, werden nicht eingespielt. Was CON10ER ausgelassen hat, steht mit Grund im Bericht.

- Alles landet im Mandanten, in den du einspielst. Backup-Ziele, Tresor-Einträge und Hosts anderer Mandanten lassen sich nicht zuordnen.
- Fehlt dir das Recht zu deployen oder braucht ein Deploy hier eine Vier-Augen-Freigabe, kommt nur der **Entwurf** eines Stacks zurück. Brauchen Wiederherstellungen eine Freigabe, holst du Daten einzeln unter **Backups** zurück.
- Einträge des Audit-Logs aus der Datei tragen den Hinweis **Aus einer Sicherung eingespielt**. CON10ER kann nicht belegen, dass sie echt sind.

Die Wiederherstellung eines ganzen Servers durch den Betreiber übernimmt weiterhin alles.
