---
title: Freigaben und Pläne
summary: Änderungen des Assistenten sind Pläne aus Schritten. Du gibst alle oder einzelne Schritte frei und wählst den Zeitpunkt – sofort oder im Wartungsfenster.
order: 30
related: [assistent/regeln, assistent/einstellungen, zugriff/benutzer-und-rollen]
open_in: /approvals
open_in_label: Freigaben
keywords: [freigabe, approval, plan, schritt, vier-augen, stufe, risiko, ablehnen, zeitpunkt]
updated: 0.2.0
---

Will der Assistent etwas ändern, legt er einen **Plan** an. Er erscheint im Chat, in der Glocke oben rechts und unter **Freigaben**.

## Einen Plan prüfen {#pruefen}

Jeder Schritt zeigt, was passiert, auf welchem Host und mit welchem Risiko. Bei Compose-Änderungen siehst du den Unterschied als Diff. Schritte, die CON10ER selbst einfügt (Backup vorher, Healthcheck danach), sind markiert.

## Freigeben {#freigeben}

- **Alle freigeben:** Der ganze Plan läuft.
- **Nur Schritt 1 + 2 freigeben:** Die Schritte bauen aufeinander auf; du gibst immer die ersten n frei. Der Rest bleibt als offene Freigabe stehen.
- **Zeitpunkt wählen:** sofort, in einem Wartungsfenster oder zu einem eigenen Zeitpunkt.
- **Ablehnen:** Nichts passiert.

## Stufen {#stufen}

Jedes Werkzeug gehört zu einer Stufe:

| Stufe | Beispiele | Standard |
|---|---|---|
| Lesen | Container, Logs, Stacks, Scans, Handbuch ansehen | automatisch |
| Ändern | Starten, Stoppen, Compose bearbeiten, deployen, Backups starten | Freigabe durch 1 Person |
| Zerstörend | Container entfernen | Freigabe von 2 Personen |
| Gesperrt | Terminals, Dateien, Secrets, Benutzer, Tokens, Einstellungen | nie erlaubt |

Die Stufen stellst du unter **Einstellungen › KI-Assistent › Freigabe-Stufen** ein, ebenso nach wie vielen Minuten offene Freigaben verfallen.

## Regeln für Freigaben {#regeln}

- Niemand gibt seine eigene Anfrage frei.
- Dienstkonten und API-Tokens geben nie frei.
- Wer freigibt, braucht `approval:decide` und die Rechte jedes Schritts.
- Vier-Augen-Prinzip heißt: zwei verschiedene Personen.

## Schritte nur für Menschen {#menschen}

Manches darf nur ein Mensch tun, etwa den Fingerprint eines SFTP-Ziels mit der Angabe des Anbieters vergleichen oder einen öffentlichen Schlüssel beim Anbieter eintragen. Solche Schritte nennt der Assistent ausdrücklich als Aufgabe für dich; sie sind kein Teil des Plans, den CON10ER ausführt.
