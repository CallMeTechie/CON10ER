---
title: Ansicht übernehmen
summary: Als Betreiber siehst du CON10ER für begrenzte Zeit so wie ein Mandanten-Admin, eine bestimmte Person oder ein Provider – mit Grund, Hinweis an die Betroffenen und vollständigem Protokoll.
order: 40
related: [mandanten/provider, mandanten/verwalten, zugriff/benutzer-und-rollen]
open_in: /settings/server/support-access
open_in_label: Support-Zugänge
keywords: [ansicht übernehmen, view as, impersonation, support, warum sieht sie das, nur ansehen, ändern erlauben, betreiber-support]
updated: 0.6.0
---

Meldet jemand „ich sehe die Backups nicht“, musst du nicht raten: Du übernimmst seine Ansicht und siehst CON10ER genau so, wie er es sieht – mit seinen Rechten, in seinem Mandanten.

## Starten {#starten}

Den orangen Knopf **Ansicht übernehmen** findest du unter **Einstellungen › Server › Mandanten** (für einen Mandanten) und unter **Einstellungen › Mandant › Benutzer & Rollen** (für eine Person). Orange heißt: ein Werkzeug des Betreibers – die Admins des Mandanten sehen den Knopf nicht.

Im Dialog wählst du:

- **Als wen?** – als *Mandanten-Admin* (alles, was ein Admin dieses Mandanten sieht), als *bestimmter Benutzer* (genau die Rechte dieser Person) oder als *Provider-Admin* (nur bei Provider-Mandanten, mit seinen Unter-Mandanten).
- **Grund** – z. B. die Ticket-Nummer. Er steht im Audit-Log und im Hinweis an die Betroffenen.
- **Dauer** – 15 Minuten bis zur längsten Dauer, die unter Support-Zugänge erlaubt ist. Danach endet die Ansicht von selbst; **+15 Min** verlängert, aber nie über die längste Dauer hinaus.
- **Modus** – **Nur ansehen** (Vorgabe) oder **Ändern erlauben**.

## Woran du sie erkennst {#rahmen}

Ein Rahmen um alles heißt: Du bist nicht in deiner eigenen Ansicht. Die Farbe zeigt, wessen Ansicht es ist – grün eine Person, blau-violett ein Mandanten-Admin, lila ein Provider. Oben steht eine Leiste mit dem Modus, der Restzeit und **Beenden – zurück zu meiner Ansicht**; unten in der Seitenleiste dieselbe Rückkehr.

Solange die Ansicht läuft, sind deine eigenen Werkzeuge weg: die Server-Einstellungen, dein Benutzermenü und deine persönlichen Einstellungen. Der Mandanten-Umschalter ist fest (Schloss), der KI-Assistent ist aus.

## Nur ansehen und Ändern erlauben {#modus}

In **Nur ansehen** lehnt der Server jede Änderung ab, bevor sie ausgeführt wird – auch Terminals, Shells und Datei-Downloads. Logs lesen geht. Jeder Versuch steht als *gesperrt* im Audit-Log.

**Ändern erlauben** muss unter Support-Zugänge zugelassen sein und fragt beim Start erneut deinen zweiten Faktor ab (ohne zweiten Faktor dein Passwort). Dann gelten die Rechte der übernommenen Ansicht – nie mehr, als du selbst hast, und nie Rechte des ganzen Servers.

In keiner Ansicht möglich: Werte von Secrets anzeigen, das Support-Paket, der KI-Assistent, Freigaben im Namen der Person und alles an deinem eigenen Konto.

## Warum sieht sie das? {#warum}

In der Ansicht einer Person gibt es in der grünen Leiste das Support-Werkzeug **Warum sieht sie das?**. Es erklärt aus den echten Rollen, Gruppen und Host-Zuweisungen der Person, welche Rechte die aktuelle Seite braucht, welche sie hat und wo sie fehlen – und wer das ändern kann. Die Person sieht das Werkzeug nicht.

## Wer erfährt davon? {#hinweis}

Jeder Start, jedes Ende, jede geöffnete Seite und jede Aktion steht im **Server-Audit-Log** und im **Audit-Log des Mandanten** – als „Marc Backes für Lena Fischer“. Die betroffene Person und die Admins des Mandanten bekommen einen Hinweis im **Eingang** und per E-Mail. Wer informiert wird, legt nur der Betreiber unter **Support-Zugänge** fest; der Mandant kann den Hinweis nicht abschalten.

## Sicherheit {#sicherheit}

Die Ansicht hängt an deiner Anmeldesitzung: Sie gilt nur in dieser Sitzung, endet mit ihr (Abmelden, Ablauf, Beenden der Sitzung) und lässt sich nicht mit einem API-Token starten oder nutzen. Unter Support-Zugänge siehst du alle gerade aktiven Ansichten und kannst jede beenden.
