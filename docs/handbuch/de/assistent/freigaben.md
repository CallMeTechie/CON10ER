---
title: Freigaben und Pläne
summary: Änderungen des Assistenten sind Pläne aus Schritten. Du gibst alle oder einzelne Schritte frei und wählst den Zeitpunkt – sofort oder im Wartungsfenster.
order: 30
related: [assistent/regeln, assistent/einstellungen, zugriff/benutzer-und-rollen]
open_in: /approvals
open_in_label: Freigaben
keywords: [freigabe, approval, plan, schritt, vier-augen, stufe, risiko, ablehnen, zeitpunkt]
updated: 0.12.0
---

Will der Assistent etwas ändern, legt er einen **Plan** an. Er erscheint im Chat, im **Eingang** oben rechts und unter **Freigaben**. Im eingebauten Chat laufen in der Stufe **Selbständig** die meisten Änderungen ohne Freigabe, siehe [Wie selbständig der Assistent arbeitet](hb:assistent/chat#selbstaendig).

## Einen Plan prüfen {#pruefen}

Jeder Schritt zeigt, was passiert, auf welchem Host und mit welchem Risiko: **niedrig**, **mittel**, **hoch** oder **kritisch**. Schritte, die du selbst erledigst, tragen **DU**. Bei Compose-Änderungen siehst du den Unterschied als Diff. Schritte, die CON10ER selbst einfügt (Backup vorher, Healthcheck danach), sind markiert. Secrets in einem Plan erscheinen nur als „[versiegelt]“.

## Freigeben {#freigeben}

- **Ausführen:** Der ganze Plan läuft (früher „Alle freigeben“).
- **Nur Schritt 1 + 2 ausführen:** Die Schritte bauen aufeinander auf; du gibst immer die ersten n frei. Der Rest bleibt als offene Freigabe stehen.
- **Gefährliche Schritte** des Assistenten (Stack mit Volumes löschen, Volume entfernen, Wiederherstellen, Host entfernen) laufen nur, wenn du den Namen des Betroffenen eintippst.
- **Secrets:** Wer zuerst freigibt, kann die Quelle eines Secret-Werts noch wechseln – aus dem Tresor, von CON10ER erzeugt oder selbst eingegeben.
- **Zeitpunkt wählen:** sofort, in einem Wartungsfenster oder zu einem eigenen Zeitpunkt.
- **Ablehnen:** Nichts passiert.

## Stufen {#stufen}

Jedes Werkzeug gehört zu einer Stufe:

| Stufe | Beispiele | Standard |
|---|---|---|
| Lesen | Container, Logs, Stacks, Scans, Handbuch ansehen | automatisch |
| Ändern | Starten, Stoppen, Compose bearbeiten, deployen, Backups starten | Freigabe durch 1 Person |
| Kritisch | Container oder Volumes entfernen, wiederherstellen, Server-Update, Benutzer und Rollen-Zuweisungen | Freigabe durch 1 Person; mit der Vier-Augen-Regel durch Personen, die Vier-Augen-Freigaben erteilen dürfen |
| Gesperrt | Terminals, Dateien, Secret-Werte im Klartext, Tresor-Einträge löschen, Tokens, Rollen-Definitionen, Anmeldung, Not-Aus | nie erlaubt |

Die Stufen stellst du unter **Einstellungen › Mandant › KI-Assistent › Freigabe-Stufen** ein, ebenso nach wie vielen Minuten offene Freigaben verfallen.

## Regeln für Freigaben {#regeln}

- Niemand gibt seine eigene Anfrage frei. Pläne aus deinem eigenen Chat darfst du freigeben, solange dein Mandant keine zweite Person verlangt.
- Dienstkonten und API-Tokens geben nie frei.
- Wer freigibt, braucht `approval:decide` und die Rechte jedes Schritts.
- Vier-Augen ist standardmäßig aus; wo es gilt und wer freigeben darf, steht unter [Vier-Augen-Freigaben](hb:zugriff/vier-augen).

## Schritte nur für Menschen {#menschen}

Manches darf nur ein Mensch tun, etwa den Fingerprint eines SFTP-Ziels mit der Angabe des Anbieters vergleichen, ein Token eintragen oder den Agent-Befehl auf einem Host ausführen. Solche Schritte stehen im Plan mit **DU**. Du gibst sie mit frei wie jeden anderen Schritt.

Erreicht die Ausführung einen DU-Schritt, **hält der Plan an** und wartet auf dich. Im Chat und auf der Seite der Freigabe siehst du, was zu tun ist, mit einem Link an die richtige Stelle:

- **Host-Schlüssel bestätigen:** **Abrufen**, den Fingerprint mit der Angabe des Anbieters vergleichen, ankreuzen und **Bestätigen und weiter**.
- **Wert eintragen**, etwa ein restic-Passwort oder Token: eintragen oder **Erzeugen**, dann **Speichern und weiter**. Der Wert wird verschlüsselt gespeichert und nur dem Schritt übergeben, der ihn braucht – nie dem Assistenten.
- **Etwas erledigen**, etwa den öffentlichen Schlüssel beim Anbieter eintragen: erledigen, dann **Erledigt – weiter**. Manches erkennt CON10ER selbst, etwa wenn sich ein neuer Agent verbindet.

DU-Schritte erledigt, wer den Plan beantragt hat oder ihn freigeben dürfte – immer ein Mensch mit Anmeldung, nie ein Dienstkonto. Sie zählen nicht gegen das Tageslimit. Brauchst du länger, bleibt der Plan stehen; du kannst ihn auf der Seite der Freigabe abbrechen.
