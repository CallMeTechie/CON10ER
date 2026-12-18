---
title: Provider und Unter-Mandanten
summary: Ein Provider verwaltet eigene Kunden als Unter-Mandanten – mit dem Kontingent, das der Betreiber ihm gibt.
order: 50
related: [mandanten/verwalten, mandanten/ansicht-uebernehmen, lizenz/editionen]
open_in: /settings/provider/sub-tenants
open_in_label: Unter-Mandanten
keywords: [provider, reseller, unter-mandant, sub-tenant, kontingent, kunden, provider-admin]
updated: 0.6.0
---

Ein Provider ist ein Mandant, der eigene Kunden betreut – etwa ein IT-Dienstleister, der für mehrere Kanzleien und Praxen Container betreibt. Jeder Kunde ist ein **Unter-Mandant**: Er sieht nur sich selbst, der Provider sieht alle seine Unter-Mandanten, der Betreiber sieht alles.

## Provider einrichten (Betreiber) {#einrichten}

Provider gehören zur **Provider-Edition**. Unter **Einstellungen › Server › Mandanten** legst du einen Mandanten **als Provider** an oder machst einen bestehenden in seiner Detailseite mit **Als Provider führen** zum Provider. Unter **Kontingent ändern** legst du fest, wie viele Unter-Mandanten, Hosts und wie viel Speicher der Provider insgesamt haben darf. Jeder Unter-Mandant zählt wie jeder Mandant gegen die Mandanten-Zahl deiner Lizenz.

Die Liste der Mandanten zeigt Provider als Baum: der Provider mit seinen Unter-Mandanten eingerückt darunter. Hosts weist weiterhin der Betreiber zu.

## Unter-Mandanten verwalten (Provider-Admins) {#verwalten}

Die Admins eines Provider-Mandanten finden in den Einstellungen die lila Gruppe **Provider**:

- **Unter-Mandanten** – anlegen, Admin anlegen, Kontingent ändern, sperren und **Öffnen**.
- **Kontingente** – was der Betreiber dir gibt und wie du es verteilst. Ein Unter-Mandant bekommt nie mehr, als der Provider noch übrig hat.
- **Branding** – Logo und Farbe für deine Kunden; kommt in einer späteren Version.

Im Mandanten-Umschalter siehst du nur deinen Provider und seine Unter-Mandanten. In einem Unter-Mandanten arbeitest du mit den Rechten seiner Admins; die Server-Einstellungen sehen weder du noch deine Kunden.

## Ansicht übernehmen für Provider {#ansicht}

Erlaubt der Betreiber unter **Support-Zugänge** „Betreiber und Provider-Admins“, dürfen Provider-Admins die Ansicht ihrer eigenen Unter-Mandanten übernehmen – nie die anderer Mandanten. Der Betreiber kann zusätzlich die **Provider-Ansicht** übernehmen (lila Rahmen) und darin zwischen dem Provider und seinen Unter-Mandanten wechseln.
