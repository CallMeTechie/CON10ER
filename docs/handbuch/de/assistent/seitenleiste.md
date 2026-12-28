---
title: Der Assistent auf jeder Seite
summary: Öffne den Assistenten auf jeder Seite. Er sieht, was du gerade ansiehst, erledigt Aufgaben selbst und fragt nur bei Heiklem nach – du siehst live zu und kannst rückgängig machen.
order: 15
related: [assistent/chat, assistent/freigaben, tresor/ueberblick, zugriff/vier-augen]
keywords: [seitenleiste, panel, dock, assistent öffnen, kontext, seite, zeig mir, rückgängig, anhalten, live, mitverfolgen, tresor, secret, ausführen, anpassen, gefährlich, bestätigen]
updated: 0.14.0
questions: Wie ändere ich die compose.yaml mit dem Assistenten? | Kann der Assistent ein Secret aus dem Tresor setzen? | Wie mache ich eine Änderung des Assistenten rückgängig?
---

Der Assistent ist nicht nur unter **KI-Assistent** erreichbar, sondern auf **jeder Seite**: Klicke oben auf **Assistent**. Rechts öffnet sich eine Seitenleiste; der Knopf bleibt gefüllt, solange sie offen ist. Du kannst die Seite wechseln – die Unterhaltung bleibt dieselbe.

## Die Seitenleiste {#leiste}

- **Reiter „Assistent“ und „Hilfe“:** Die Hilfe zu Seiten und Feldern (das **?**) erscheint im selben Platz. Mit **Assistent dazu fragen** stellst du die Frage zum gerade gelesenen Abschnitt.
- **Breite:** Ziehe am Griff links (oder nutze die Pfeiltasten auf dem Griff), 360 bis 720 Pixel. CON10ER merkt sich die Breite für dich.
- **Über der Seite:** Die Leiste liegt über dem rechten Teil der Seite und verändert deren Größe nicht. Du kannst die Seite daneben weiter bedienen und scrollen. Was darunter liegt, siehst du nach **Einklappen** oder **Schließen**; auch **Esc** schließt die Leiste, solange du nicht in einem Feld der Seite tippst.
- **Oben rechts:** **Verlauf** (frühere Unterhaltungen, neue Unterhaltung), **KI-Einstellungen** (das Zahnrad, siehe [Wie selbständig der Assistent arbeitet](hb:assistent/chat#selbstaendig)), **Als Vollbild öffnen** (die Seite KI-Assistent mit derselben Unterhaltung), **Einklappen** (ein schmaler Rand bleibt stehen) und **Schließen**.
- Die Leiste passt immer genau in die Fensterhöhe; der Verlauf scrollt in ihr, die Seite wird dadurch nicht länger.

Es gibt **eine Unterhaltung je Person** über alle Seiten. Ältere Unterhaltungen findest du im Verlauf und auf der Seite KI-Assistent.

## Was der Assistent sieht {#kontext}

Unter der Kopfzeile steht der **Kontext**, zum Beispiel „Stack nextcloud · compose.yaml“ oder „Domains · Übersicht“. Diese Angabe geht mit jeder Nachricht an den Assistenten, damit „hier“ und „das“ eindeutig sind. Mit **×** nimmst du einen Eintrag für diese Seite heraus; das Auge daneben heißt: Der Assistent bekommt mit, welche Seite du ansiehst.

Der Kontext nennt nur, was auf dem Bildschirm ist. Er gibt dem Assistenten **keine** zusätzlichen Rechte: Jedes Werkzeug prüft deine Rechte selbst. Unter dem Eingabefeld schlägt die Leiste passende Aufgaben für die Seite vor, etwa **Speicherlimit ändern** auf einem Stack – solange kein Plan wartet.

## Pläne prüfen und ausführen {#plan}

Die meisten Änderungen erledigt der Assistent sofort und zeigt sie als Karte **Ohne Nachfrage ausgeführt**, siehe [Wie selbständig der Assistent arbeitet](hb:assistent/chat#selbstaendig). Für alles, was löscht oder heikel ist, zeigt er einen **Plan** als Karte. Jeder Schritt sagt genau, was passiert:

- **Compose-Änderungen** Zeile für Zeile mit Zeilennummern (rot entfernt, grün neu).
- **Domains**: neue Route (Adresse → Stack), Zieldienst und Port, Zertifikat und DNS.
- **Secrets**: welcher Wert gesetzt wird – immer verdeckt, siehe [Tresor und Secrets](#tresor).
- Das **Risiko** je Schritt (niedrig, mittel, hoch) und Schritte, die CON10ER nach seinen Regeln einfügt (Backup vorher, Healthcheck danach).

Du entscheidest mit den Knöpfen unter dem Plan:

- **Ausführen:** Die ausgewählten Schritte laufen. Mit den Kästchen wählst du einen Anfang des Plans; der Rest bleibt als offene Anfrage stehen.
- **Anpassen:** Schreib, was anders sein soll. Deine Nachricht ersetzt den Plan, der Assistent schlägt einen neuen vor.
- **Ablehnen:** Nichts passiert.

Standardmäßig laufen die Schritte sofort; über **ändern** wählst du ein Wartungsfenster oder einen eigenen Zeitpunkt. Hat dein Mandant das Vier-Augen-Prinzip eingeschaltet, gilt es auch hier: Dann gibt eine zweite berechtigte Person frei, siehe [Vier-Augen-Freigaben](hb:zugriff/vier-augen).

## Gefährliche Schritte {#gefaehrlich}

Einen Stack samt Volumes löschen, ein Volume entfernen, eine Sicherung zurückspielen oder einen Host entfernen: Solche Schritte führt CON10ER nur aus, wenn du den **Namen** des Betroffenen eintippst. Der Dialog zeigt, was verloren geht, und ob CON10ER vorher eine Sicherung anlegt. CON10ER prüft den eingetippten Namen auf dem Server noch einmal – auch wenn der Assistent den Schritt vorschlägt.

## Live mitverfolgen {#live}

Nach **Ausführen** zeigt die Karte jeden Schritt mit seinem Stand (erledigt, läuft, wartet). Du kannst dabei die Seite wechseln, der Plan läuft weiter.

- **Nach diesem Schritt anhalten:** Der laufende Schritt wird fertig, die übrigen Schritte warten danach als neue Anfrage. Ein Healthcheck bleibt bei seinem Deploy.
- Die **Seite aktualisiert sich**: Ändert der Plan den Stack, den du ansiehst, lädt der Editor den Entwurf neu und markiert die geänderten Zeilen kurz grün. Gesetzte Secrets und neu angelegte Domain-Routen werden hervorgehoben. Oben auf der betroffenen Seite steht „Der Assistent arbeitet hier gerade“.
- **Zeig mir** öffnet die betroffene Seite und markiert die Änderung. Verdeckt die Leiste zu viel davon, klappt sie sich ein; ein Klick auf den Rand holt sie zurück.

## Zugang zur App {#zugang}

Hat ein Plan eine App installiert oder einen Stack ausgerollt, zeigt seine Karte danach das Feld **Zugang**: die Adresse, ob sie schon erreichbar ist, den Benutzer, die von CON10ER erzeugten Passwörter der Vorlage und die DNS-Einträge, die CON10ER gesetzt hat.

Passwörter sind verdeckt. Das Auge zeigt den Wert, **Kopieren** kopiert ihn, ohne ihn anzuzeigen. Beides geht nur mit dem Recht `stack:secrets.read` und steht im Audit-Log; ohne das Recht siehst du nur den Namen. Das Sprachmodell bekommt die Werte nie. Hast du ein Passwort in der App geändert, zeigt CON10ER weiter das von der Installation.

## Rückgängig machen {#rueckgaengig}

Ist der Plan fertig, erscheint unten der Hinweis **Geändert durch den Assistenten** mit **Rückgängig**; dieselbe Schaltfläche steht auf der Karte, etwa **Rückgängig (Revision 14)**. Bei Compose-Änderungen rollt CON10ER dann die Revision von vorher wieder aus.

Rückgängig geht nur, solange niemand den Stack seitdem noch einmal geändert hat (neuer Entwurf oder neues Deploy). Sonst bittest du den Assistenten um einen neuen Plan. Andere Änderungen – etwa neue Tresor-Werte oder Domain-Routen – macht CON10ER nicht mit einem Klick rückgängig; auch dafür schlägt der Assistent einen Plan vor.

## Tresor und Secrets {#tresor}

Im eingebauten Assistenten gilt für den [Tresor](hb:tresor/ueberblick):

- **Lesen:** Der Assistent liest Einträge mit `vault_read` – Name, Art, Zweck, Ziele und ob er ihn nutzen darf. Den Wert bekommt er nie zu sehen; im Chat, im Plan und im Audit-Log steht er als `••••`. CON10ER setzt den Wert erst in dem Schritt ein, der ihn braucht, zum Beispiel als Stack-Secret.
- **Speichern:** Der Assistent legt Einträge an und speichert neue Werte – erzeugt von CON10ER oder von dir eingetragen –, immer als Schritt eines Plans, den du freigibst.
- **Löschen nie:** Tresor-Einträge löscht nur ein Mensch. CON10ER sperrt das im Werkzeug, im Plan und in der API; ein Versuch steht als verweigert im Audit-Log.

Setzt ein Plan ein Secret, zeigt der Schritt ein geschütztes Feld mit der Herkunft des Werts: **aus Tresor-Eintrag … übernommen**, **von CON10ER zufällig erzeugt** oder **trägt ein Mensch ein**. Bevor du ausführst, kannst du stattdessen **zufällig erzeugen (32 Zeichen)** oder **selbst eingeben** wählen. Mit dem Auge zeigst du einen versiegelten Wert an, wenn du die Secrets des Stacks lesen darfst (`stack:secrets.read`); das steht im Audit-Log. Werte aus dem Tresor lassen sich nicht anzeigen.

Die Einstellungen eines Eintrags gelten weiter: Ist die KI-Nutzung eines Eintrags **aus** oder nicht für den eingebauten Assistenten freigegeben, verwendet ihn der Assistent nicht. Werte speichern darf er nur, wenn du selbst `vault:manage` hast. MCP-Verbindungen und Dienstkonten speichern keine Tresor-Werte.

## Rechte und Audit-Log {#rechte}

Der Assistent handelt mit **deinen** Rechten, begrenzt auf die Rolle Assistent und die Einstellungen unter **Was darf der Assistent höchstens?** Gefährliche Schritte bestätigst du immer selbst. Im Audit-Log steht jede Aktion als „durch Assistent, freigegeben von …“ mit deinem Namen; was ohne Nachfrage lief, als „selbständig durch den Assistenten, im Auftrag von …“. Schaust du als Betreiber in einen Mandanten hinein (Ansicht als …), ist der Assistent dort aus.
