---
title: Vier-Augen-Freigaben
summary: Wo eine zweite Person zustimmen muss, legst du selbst fest – standardmäßig ist Vier-Augen überall aus.
order: 65
related: [assistent/freigaben, zugriff/host-terminal, zugriff/benutzer-und-rollen]
open_in: /settings/tenant/approvals
open_in_label: Freigaben & Vier-Augen
keywords: [vier-augen, four eyes, freigabe, zweite person, antrag, genehmigung, deploy, restore, host-terminal]
updated: 0.4.3
---

**Vier-Augen** heißt: Bevor etwas passiert, muss eine zweite Person zustimmen. Das ist **standardmäßig überall aus**. Ein Administrator schaltet es nur dort ein, wo es wirklich schützt.

## Regeln {#regeln}

Unter **Einstellungen › Mandant › Freigaben & Vier-Augen** gibt es pro Mandant fünf Schalter:

| Regel | Was sie zurückhält |
|---|---|
| Host-Terminal | eine Shell auf einem Host öffnen |
| Deploy auf bestimmte Hosts oder Tags | Stacks deployen, aus Git übernehmen, zurückrollen, starten, stoppen, neu starten oder entfernen, auch das Deploy nach einer Domain-Änderung – auf allen Hosts oder nur auf Hosts mit bestimmten Labels (z. B. `env=prod`) |
| Kritische Pläne des KI-Assistenten | Pläne mit Schritten der Stufe kritisch |
| Backup wiederherstellen | Restore in place oder in ein neues Volume |
| KI-Schreibaktionen mit Tresor-Zugang | Schreibaktionen des Assistenten oder von MCP (z. B. ein Pull Request auf GitHub) mit einem Tresor-Eintrag, der für Schreibaktionen eine Freigabe verlangt – siehe [GitHub-Token für den Assistenten](hb:tresor/ki-github#freigabe) |

Pro Regel stellst du ein, wann ein Antrag verfällt (Standard 24 Stunden).

## Wer freigeben darf {#wer}

Wer Vier-Augen-Freigaben erteilen darf, legt ein Administrator im **Benutzerprofil** fest: **Darf Vier-Augen-Freigaben erteilen**. Nur diese Personen geben frei, und **niemand gibt den eigenen Antrag frei**. Wer freigibt, braucht außerdem die Rechte jedes Schritts.

## So läuft ein Antrag {#ablauf}

Greift eine Regel, passiert nichts sofort. CON10ER legt einen **Antrag** an; er erscheint unter **Freigaben**, im **Eingang** und über die Benachrichtigungen. Nach der Freigabe führt CON10ER die Aktion mit den Rechten der Person aus, die sie beantragt hat. Beim Host-Terminal öffnet die Freigabe das Terminal des Hosts für eine Stunde. Automatische Deploys (Git-Webhook, Git-Abfrage, Auto-Update von Images) deployen unter der Regel nicht selbst: CON10ER stellt einen Antrag im Namen der Person, die Git bzw. den Job eingerichtet hat, und benachrichtigt.

Gibst du einem Stack eine Domain ([Domain-Assistent](hb:domains/projekt) oder Werkzeug `domains_apply`), speichert CON10ER Routen und neue Revision sofort; nur das Deploy wartet auf die Freigabe. Der Tab **Domains** des Stacks zeigt dann „wartet auf Freigabe“ mit einem Link zum Antrag. Ein Plan des Assistenten mit diesem Deploy braucht von vornherein eine Vier-Augen-Freigabe.

Für Pläne, die der Assistent selbst stellt (MCP, API), braucht es zwei freigebende Personen; für Anträge einer Person (auch aus dem Chat) eine weitere Person.

## Edition {#edition}

Vier-Augen-Freigaben gehören zur Edition **Pro**. Ohne sie bleiben die Schalter sichtbar, lassen sich aber nicht einschalten. Läuft die Lizenz ab, gelten eingeschaltete Regeln weiter – ein Schutz schaltet sich nie von selbst ab.

## Bestehende Installationen {#update}

Bis 0.3.0 brauchten kritische Pläne des Assistenten zwei Personen. Wo das galt, startet die Regel **Kritische Pläne des KI-Assistenten** nach dem Update eingeschaltet, und alle, die bisher Pläne freigeben durften, dürfen auch Vier-Augen-Freigaben erteilen. Alle anderen Regeln starten ausgeschaltet.
