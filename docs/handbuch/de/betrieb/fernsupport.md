---
title: Fernsupport
summary: Der CON10ER-Support schaut direkt auf deinen Server – nur wenn du einen Zugang freigibst, zeitlich begrenzt, im roten Rahmen und jederzeit trennbar. Dein Server öffnet dafür keinen Port.
order: 100
related: [mandanten/ansicht-uebernehmen, zugriff/audit-log, betrieb/haertung]
open_in: /help/remote
open_in_label: Fernsupport
keywords: [fernsupport, remote support, support-code, hersteller-support, fernwartung, sofort trennen, support.con10er.com, relay]
questions: Wie gebe ich dem Support Zugriff?|Wie trenne ich den Support sofort?|Muss ich dafür einen Port öffnen?
updated: 0.8.0
---

Manchmal ist es am schnellsten, wenn der CON10ER-Support selbst draufschaut. Mit **Fernsupport** gibst du dafür einen Zugang frei – für eine Stunde, einen Tag oder eine Woche, nur für die Mandanten, die du auswählst, und standardmäßig nur zum Ansehen.

## Zugang freigeben {#freigeben}

Unter **Hilfe & Support › Fernsupport** wählst du:

- **Wie lange?** – 1 Stunde, 24 Stunden oder 7 Tage. Danach endet die Freigabe von selbst.
- **Was darf der Support?** – **Nur ansehen** (Vorgabe): Er sieht deinen Server wie du, kann aber nichts ändern. **Ändern erlauben**: Er darf z. B. Container neu starten; du bekommst zu jeder Änderung eine Nachricht im Eingang. Ob „Ändern erlauben“ überhaupt geht, legt der Betreiber unter Support-Zugänge fest.
- **Welche Mandanten?** – nur diese sieht der Support. Die Server-Einstellungen sieht er nie.

Mit **Zugang freigeben** baut dein Server eine Verbindung zu support.con10er.com auf und zeigt dir einen **Support-Code** wie `C10-4827-KQ`. Den gibst du nur dem CON10ER-Support, am besten als Antwort auf dein Ticket.

## So funktioniert es {#ablauf}

1. Dein Server baut **selbst** eine verschlüsselte Verbindung zu support.con10er.com auf. Du musst keinen Port öffnen und nichts an deiner Firewall ändern.
2. Der Support meldet sich im Shop von CON10ER an, gibt deinen Code ein und sieht deinen Server im Browser – immer mit **rotem Rahmen** und der Leiste „Fernsupport bei …“.
3. Dein Server prüft selbst, ob die Anmeldung wirklich vom Shop kommt, und lässt nur die erste Person des Supports mit diesem Code herein.
4. Nach Ablauf der Zeit oder mit **Sofort trennen** ist die Verbindung weg.

## Was der Support gerade tut {#live}

Solange der Support verbunden ist, steht oben auf der Seite **Support ist verbunden** mit dem Namen der Person, dem Umfang und der Restzeit. Darunter siehst du live, was sie tut: welche Seiten sie öffnet, was gesperrt wurde, welche Notiz sie dir hinterlassen hat. Alles steht auch in deinem **Audit-Log** – als „Hersteller-Support (Name)“.

## Trennen {#trennen}

**Sofort trennen** beendet die Verbindung im selben Moment, auch offene Protokolle und Terminals. **Freigabe zurückziehen** macht den Code ungültig, bevor ihn jemand benutzt. Läuft die Zeit ab, passiert dasselbe von selbst. Kann CON10ER das Ende nicht speichern, etwa weil die Datenbank gerade nicht antwortet, ist der Support trotzdem draußen: Du bekommst eine Meldung und kannst es noch einmal versuchen, CON10ER holt es auch von selbst nach. Unter **Frühere Freigaben** findest du jede alte Freigabe mit Dauer und dem passenden Ausschnitt aus dem Audit-Log.

## Was der Support nie kann {#grenzen}

Auch mit „Ändern erlauben“ bleiben gesperrt: Benutzer, Rollen und API-Tokens, alle Werte von Secrets im Klartext, dein Audit-Log und deine Benachrichtigungskanäle, das Support-Paket, Domains und DNS, Host-Terminals und alles, was den ganzen Server betrifft.

**Tresor:** Mit „Nur ansehen“ sieht der Support nur Namen, Zweck und Verwendung deiner Tresor-Einträge. Mit „Ändern erlauben“ legt er zusätzlich Einträge der Arten Token, Benutzer/Passwort und Secret an, speichert neue Werte (nur Wert, Benutzername und Beschreibung) und verknüpft Stack-Secrets mit Einträgen. Werte im Klartext sieht er nie, Git- und Registry-Zugänge, Ziele und KI-Nutzung bleiben bei dir, und **gelöscht wird im Fernsupport nie** – auch nicht durch seinen Assistenten. Jede Änderung steht im Audit-Log als „Hersteller-Support (Name)“.

## Für Betreiber {#betreiber}

Unter **Einstellungen › Server › Support-Zugänge** legst du fest, ob Fernsupport-Freigaben überhaupt möglich sind (Vorgabe: ja, aber nur durch Betreiber) und ob auch Mandanten-Admins für ihren eigenen Mandanten freigeben dürfen (Vorgabe: nein). Schaltest du Fernsupport aus, werden alle laufenden Verbindungen sofort getrennt. Die Zeile **Support-Verbindung** unter Status & Diagnose zeigt, ob support.con10er.com erreichbar ist.

### Der Assistent des Supports {#support-assistent}

Seit 0.8.0 kann die Support-Person im Fernsupport ihren eigenen KI-Assistenten nutzen – den des Herstellers, über dessen Anbieter und auf dessen Kosten. Dein Anbieter-Schlüssel und dein Assistent werden dafür nicht verwendet, und der Schlüssel des Herstellers kommt nie auf deinen Server.

- Der Assistent hat **genau die Rechte der Freigabe**: dieselben Mandanten, mit „Nur ansehen“ liest und erklärt er nur, mit „Ändern erlauben“ schlägt er Änderungen vor, die die Support-Person freigibt. Deine Regeln „Was darf der Assistent höchstens?“ und der Not-Aus deines Mandanten gelten auch für ihn.
- Seine Änderungen sind Änderungen des Supports: Du siehst sie im Live-Protokoll, bekommst dazu wie gewohnt eine Nachricht und findest sie im Audit-Log als „Hersteller-Support (Name)“.
- Den Tresor nutzt er wie die Support-Person selbst (siehe [Was der Support nie kann](#grenzen)): Werte bleiben verdeckt, löschen kann er nie. Benutzer, Rollen und alles Übrige von dort bleiben auch für ihn gesperrt.
