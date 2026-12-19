---
title: Verbindung des Assistenten
summary: Ob der eingebaute Chat für deinen Mandanten eingerichtet ist – und wie du optional einen eigenen Modellanbieter mit eigenem Schlüssel hinterlegst. Ein eigener Schlüssel hat Vorrang.
order: 45
related: [assistent/einstellungen, assistent/seitenleiste, assistent/chat]
open_in: /settings/tenant/assistant?sub=connection
open_in_label: KI-Assistent › Verbindung
keywords: [verbindung, eingerichtet, eigener schlüssel, api-schlüssel, modellanbieter, anbieter, modell, basis-url, pausiert, verbindung testen]
questions: Ist der Assistent für uns eingerichtet? | Können wir einen eigenen API-Schlüssel nutzen? | Warum pausiert der Assistent?
updated: 0.8.0
---

Unter **Einstellungen › Mandant › KI-Assistent › Verbindung** siehst du, ob der eingebaute Chat für deinen Mandanten bereitsteht, und kannst einen eigenen Modellanbieter hinterlegen.

## Eingebauter Chat {#status}

- **Eingerichtet:** Wenn der Assistent eingerichtet ist, steht er allen in deinem Mandanten zur Verfügung – im Panel auf jeder Seite, mit den Rechten der Person, die ihn fragt. Du musst dafür nichts tun.
- **Nicht eingerichtet:** Für deinen Mandanten ist noch kein Modellanbieter verbunden. Mit einem eigenen Schlüssel (unten) richtest du ihn selbst ein.
- **Pausiert:** Der Assistent macht bis zum Monatsende Pause und steht ab dem 1. wieder bereit. Mit einem eigenen Schlüssel arbeitet er sofort weiter.

## Eigener Modellanbieter {#eigener-anbieter}

Optional. Trag ein:

- **Basis-URL** des Anbieters (ohne `/v1`), z. B. `https://llm.example.com`,
- **Modell**, so wie der Anbieter es erwartet, z. B. `assist-standard`,
- **API-Schlüssel**. Er wird verschlüsselt gespeichert und nie wieder angezeigt.

**Ein eigener Schlüssel hat Vorrang:** Sobald er gespeichert ist, nutzt der Chat deines Mandanten nur noch ihn. **Verbindung testen** fragt den Anbieter nach seinen Modellen; mit **Gespeicherten Schlüssel löschen** gehst du zurück zur Einrichtung ohne eigenen Schlüssel.

Die Einstellung ändern dürfen die Admins des Mandanten (Recht `assistant:manage`); jede Änderung steht im Audit-Log, der Schlüssel nie.

> [!HINWEIS]
> Werkzeuge, Freigabe-Stufen und der Not-Aus gelten unabhängig davon, welcher Anbieter antwortet – siehe [Stufen, Werkzeuge und Not-Aus](hb:assistent/einstellungen).
