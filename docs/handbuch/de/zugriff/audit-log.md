---
title: Audit-Log
summary: Jede Aktion steht mit Person, Zeit und Ergebnis im Audit-Log. Eine Hash-Kette zeigt, ob jemand Einträge verändert hat.
order: 50
related: [zugriff/benutzer-und-rollen, container/logs-und-terminal, assistent/ueberblick]
open_in: /settings/tenant/audit
open_in_label: Audit-Log des Mandanten
keywords: [verdeckt, aufdecken, sternchen, datenschutz, persönliche daten, löschen, audit, audit-log, protokoll, nachvollziehen, hash-kette, integrität, wer hat, aufzeichnung]
updated: 0.2.0
---

Das **Audit-Log** beantwortet die Frage: Wer hat wann was getan? Jede Änderung, jede Anmeldung und jeder Zugriff des KI-Assistenten steht dort.

## Einträge lesen {#lesen}

Jeder Eintrag zeigt Zeit, Akteur, Aktion (etwa `stack.deploy`), Ziel und Ergebnis. Du filterst nach Aktion und Akteur. Mit **Nur Einträge dieses Kontos** in den Details eines Eintrags siehst du alles, was dasselbe Konto getan hat. Aktionen des Assistenten erkennst du am Akteur `assistant:<konto>`, automatische Aktionen an `system`.

## Verdeckte Angaben aufdecken {#aufdecken}

Angaben zu Personen sind teilweise verdeckt: Namen als `ma***`, E-Mail-Adressen als `m***@e***.de`, IP-Adressen als `203.0.***.***`. Vom Browser siehst du nur Name und System. Namen von System- und Dienstkonten bleiben lesbar.

Hast du das Recht `audit:reveal`, steht neben jedem Eintrag ein **Auge**. Damit zeigst du die Angaben dieses Eintrags vollständig, mit **Alle gezeigten aufdecken** die der ganzen Liste. Verlässt du die Seite, sind sie wieder verdeckt.

> [!HINWEIS]
> Jedes Aufdecken steht selbst im Audit-Log: wer es war und um welche Einträge es ging. Deckt der Betreiber Einträge eines Mandanten auf, sieht der Mandant das in seinem Log.

`audit:reveal` hat von den vordefinierten Rollen nur der Administrator. Ohne das Recht findet der Filter **Akteur** nur System- und Dienstkonten und deinen eigenen Namen. Der KI-Assistent, der Fernsupport und eine übernommene Ansicht decken nie auf.

**Als CSV exportieren** liefert die Angaben verdeckt. Mit `audit:reveal` kannst du beim Export auch alle Namen und Adressen wählen.

## Persönliche Daten löschen {#loeschen}

Unter **Audit-Log › Persönliche Daten** stehen gelöschte Benutzer, deren Namen noch im Log vorkommen. **Löschen** entfernt Name, E-Mail- und IP-Adressen dieser Person endgültig. Dafür brauchst du `audit:reveal` und `user:manage`.

Die Einträge selbst bleiben: Zeit, Aktion, Ergebnis und die interne Konto-ID. Statt des Namens steht dort **gelöscht**.

- **Nach einer Frist:** Im Server-Audit-Log kann der Betreiber persönliche Daten nach einer Zahl von Tagen automatisch löschen lassen, für alle Mandanten. Das ist anfangs ausgeschaltet.
- **CON10ER Cloud:** Wird ein Kunde endgültig gelöscht, verschwinden seine persönlichen Daten auch aus dem Audit-Log des Betreibers.

> [!ACHTUNG]
> Ältere Sicherungen enthalten die gelöschten Angaben weiter, bis du die Sicherungen löschst. Das gilt für Komplettsicherungen mit Audit-Log und für Sicherungen der CON10ER-Datenbank.

## Integrität prüfen {#integritaet}

Die Einträge bilden eine Hash-Kette: Jeder Eintrag enthält einen Fingerabdruck des vorigen. Mit **Integrität prüfen** stellst du fest, ob jemand die Datenbank nachträglich verändert hat.

Von persönlichen Daten enthält die Kette nur einen Abdruck. Die Prüfung bemerkt deshalb, wenn jemand einen Namen ändert, und geht trotzdem auf, wenn du ihn löschst. Sie nennt, wie viele Einträge davon betroffen sind.

Nach dem Update auf diese Version stellt CON10ER ältere Einträge einmalig im Hintergrund um. War das Log schon vorher beschädigt, meldet die Prüfung das weiterhin.

## Terminal-Aufzeichnungen {#aufzeichnungen}

Container- und Host-Terminals werden aufgezeichnet. Im Audit-Log spielst du sie wie ein Video ab.

Lesen darf, wer `audit:read` hat, etwa die Rollen Administrator und Auditor. In der Liste der Aufzeichnungen stehen Benutzernamen vollständig.
