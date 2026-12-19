---
title: Anbieter-Zugang für Mandanten freigeben
summary: Für Betreiber – welche Mandanten deinen Anbieter-Zugang mitnutzen, mit Monatslimit in Euro, Verbrauch und Kostenschätzung. Ein eigener Schlüssel des Mandanten hat Vorrang.
order: 46
related: [assistent/verbindung, assistent/einstellungen, mandanten/ueberblick]
open_in: /settings/server/ai
open_in_label: KI-Anbindung
keywords: [betreiber, mandanten freigeben, betreiber-schlüssel, monatslimit, limit, kosten, verbrauch, tokens, preise, abrechnung, pausiert, 80 prozent, neue mandanten]
questions: Wie teile ich meinen API-Schlüssel mit Mandanten? | Wie begrenze ich die Kosten je Mandant? | Wie werden die Kosten berechnet?
updated: 0.8.0
---

Als Betreiber verbindest du den Assistenten unter **Einstellungen › Server › KI-Anbindung** mit deinem Modellanbieter (Basis-URL, Modell, API-Schlüssel). Darunter legst du unter **Für Mandanten freigeben** fest, wer diesen Zugang mitnutzt – auf deine Kosten.

## Die Tabelle {#tabelle}

Je Mandant:

- **Eigener Schlüssel:** *hinterlegt* oder *keiner*. Ein eigener Schlüssel des Mandanten hat immer Vorrang; dann zählt nichts gegen deinen Zugang.
- **Betreiber-Schlüssel nutzen:** an oder aus. Dein eigener Mandant nutzt ihn **immer**, ohne Limit.
- **Limit:** Monatslimit in Euro (leer = ohne Limit).
- **Verbrauch:** die geschätzten Kosten in diesem Monat, mit Balken bis zum Limit.

Oben steht **Diesen Monat gesamt** über alle Mandanten. **Standard für neue Mandanten** legt fest, ob neu angelegte Mandanten den Zugang automatisch nutzen und mit welchem Monatslimit. Bestehende Mandanten ohne Einstellung nutzen ihn wie bis 0.7.

## Limit erreicht {#limit}

Erreicht ein Mandant sein Limit, **pausiert der Assistent für ihn bis zum Monatsende**; am 1. geht es von selbst weiter. Bei **80 %** und bei **100 %** bekommst du eine Nachricht (Benachrichtigungskanäle mit dem Ereignis `assistant.share.limit` und E-Mail an Plattform-Admins); beides steht im Server-Audit-Log. Der Mandant sieht nur „pausiert bis …“ – nicht, wer zahlt, und nichts von deinem Anbieter.

## So wird gerechnet {#kosten}

Die Kosten sind eine Schätzung:

1. CON10ER zählt bei jeder Antwort des Anbieters die gemeldeten **Eingabe- und Ausgabe-Tokens**, je Mandant und Kalendermonat (UTC).
2. Kosten = Eingabe-Tokens / 1000 × **Preis Eingabe** + Ausgabe-Tokens / 1000 × **Preis Ausgabe**. Die Preise (€ je 1000 Tokens) trägst du unter **Preise für die Kostenschätzung** ein; sie gelten ab der nächsten Anfrage, bereits gezählte Kosten ändern sich nicht.
3. Was der Anbieter dir tatsächlich berechnet, steht in seiner Rechnung – Rabatte, Zwischenspeicher oder Mindestbeträge kennt CON10ER nicht.

Anfragen über einen eigenen Schlüssel eines Mandanten werden getrennt gezählt und nie mit deinem Limit verrechnet.

> [!TIPP]
> Setz die Preise deines Anbieters, bevor du Limits vergibst – mit den Platzhalterpreisen stimmt der Verbrauch nur ungefähr.
