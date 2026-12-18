---
title: Editionen und Lizenz
summary: Was Community ohne Lizenz kann, was Pro und Provider dazubringen und wie du eine Lizenz kaufst.
order: 10
related: [lizenz/eintragen, zugriff/oidc-ldap, hosts/agent]
keywords: [lizenz, edition, community, pro, provider, betreiber, preise, kaufen, testen, activ8, hosts, mandanten, abo, lifetime, shop, upgrade, abo verwalten, con10er.com]
open_in: /settings/server/license
open_in_label: Lizenz
updated: 0.4.0
questions: Was kann CON10ER ohne Lizenz? | Was kostet Pro? | Wie viele Hosts darf ich verwalten? | Wie wechsle ich auf Provider?
---

CON10ER gibt es in Editionen. Ohne Lizenz läuft es als **Community**, mit allem, was du für den Betrieb brauchst. Eine Lizenz schaltet Funktionen für Teams und Dienstleister frei. Lizenzen kommen von **ACTIV.8**, dem Lizenzdienst des Herstellers.

## Was Community kann {#community}

Community ist kostenlos und zeitlich unbegrenzt. Du verwaltest bis zu **3 Hosts** (der lokale Docker-Host zählt mit) mit allem, was dazugehört: Container, Stacks, Images, Netzwerke und Volumes, Backups, Domains und DNS, Schwachstellen-Scans, Benachrichtigungen, das Audit-Log und der KI-Assistent mit MCP.

## Die Editionen {#editionen}

| Edition | Preis | Hosts | Dazu |
|---|---|---|---|
| Community | 0 € | 3 | – |
| Pro | 9,90 €/Monat, 99 €/Jahr oder 299 € Lifetime (bis 1.x), inkl. MwSt. | 20 | Anmeldung über OIDC und LDAP, Vier-Augen-Freigaben, Alarmregeln, App-Kataloge aus Git, Wildcard-Zertifikate |
| Provider | 790 €/Jahr netto | unbegrenzt | alles aus Pro, 25 Mandanten, eigene IP pro Mandant, eigenes Branding, bevorzugter Support |
| Provider Unlimited | 1.990 €/Jahr netto | unbegrenzt | wie Provider, unbegrenzt viele Mandanten |

Pro kannst du 14 Tage kostenlos testen. Unter **Einstellungen › Server › Lizenz** stehen die Pläne nebeneinander, dein aktueller Plan ist markiert. [In CON10ER öffnen: Lizenz](app:/settings/server/license)

Funktionen, die eine Lizenz brauchen, tragen in der Oberfläche die Kennzeichnung **PRO** oder **PROVIDER**.

## Kaufen {#kaufen}

Kaufen, wechseln und kündigen geht im Shop auf **con10er.com**. CON10ER verlinkt nur dorthin: Es kennt weder Zahlungs- noch Shop-Schlüssel.

1. Öffne **Einstellungen › Server › Lizenz**. Unter **Pläne** klickst du beim gewünschten Plan auf **Upgrade**. Bei Pro wählst du über die Links „99 € / Jahr“ oder „299 € Lifetime“ auch eine andere Laufzeit.
2. Der Shop öffnet sich in einem neuen Tab mit dem vorgewählten Plan. Dort bezahlst du.
3. Der Lizenzschlüssel (`CNTR-…`) kommt per E-Mail und steht im Kundenbereich des Shops. Dort findest du auch Rechnungen, Geräte und Offline-Dateien.

**Abo verwalten** öffnet den Kundenbereich: Laufzeit oder Plan wechseln, Zahlungsart ändern, kündigen. Der Plan, den du gerade hast, trägt die Kennzeichnung **AKTUELL**; bei kleineren Plänen steht **Wechseln**.

Welcher Shop verlinkt wird, legt der Betreiber mit `CON10ER_SHOP_URL` fest (Standard `https://con10er.com`).

## Zurück aus dem Shop {#rueckkehr}

Nach dem Kauf führt dich der Shop zurück auf die Lizenzseite. CON10ER prüft die Lizenz dann sofort bei ACTIV.8 („Lizenz wird neu geprüft…“) und zeigt danach den neuen Plan, z. B. „Pro jährlich ist aktiv. Abgerechnet bis …“. Kamen Funktionen dazu, nennt der Hinweis sie; bei Provider mit Link zu den Mandanten. Kehrst du ohne Rücksprung-Link in den Tab zurück, prüft CON10ER ebenfalls neu.

- Dauert die Antwort länger als 30 Sekunden, erscheint **Erneut prüfen**. An deinen Funktionen ändert sich bis dahin nichts.
- Hast du noch keinen Schlüssel eingetragen, trägst du den neuen Schlüssel aus der E-Mail unter **Lizenzschlüssel** ein.
- Bei einer Offline-Lizenz lädst du die neue Lizenzdatei im Kundenbereich herunter und spielst sie unter **Server ohne Internet** ein.

## Was eine Lizenz nie tut {#garantie}

Eine fehlende oder abgelaufene Lizenz **stoppt keine Container und löscht keine Daten**. Sie sperrt nur die Pro- und Provider-Funktionen. Was du damit eingerichtet hast, bleibt sichtbar und erhalten, lässt sich aber nicht ändern oder neu einrichten, bis wieder eine gültige Lizenz eingetragen ist. Mehr dazu unter [Ablauf und Kulanz](hb:lizenz/eintragen#ablauf).
