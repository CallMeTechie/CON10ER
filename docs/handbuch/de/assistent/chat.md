---
title: Der eingebaute Chat
summary: Richte einen Modellanbieter ein und chatte direkt in CON10ER. Der Assistent handelt mit deinen Rechten, begrenzt auf die Rolle Assistent.
order: 20
related: [assistent/ueberblick, assistent/freigaben, assistent/einstellungen]
open_in: /assistant
open_in_label: KI-Assistent
keywords: [chat, anbieter, modell, api-schlüssel, anthropic, messages api, eigener endpunkt, quellen, unterhaltung]
updated: 0.12.0
questions: Welche Container laufen gerade nicht? | Wie sichere ich die CON10ER-Datenbank auf meine Storage Box?
---

Im **eingebauten Chat** fragst du den Assistenten in normaler Sprache, etwa „Warum ist der Container shop-api gestern abgestürzt?“.

## Anbieter einrichten {#einrichten}

1. Öffne **Einstellungen › Server › KI-Anbindung**. [In CON10ER öffnen: KI-Anbindung](app:/settings/server/ai)
2. Klicke beim eingebauten Chat auf **Anbieter einstellen**.
3. Trag die Adresse einer Anthropic-kompatiblen Messages-API ein (Standard `https://api.anthropic.com`) oder einen eigenen Endpunkt.
4. Klicke beim **Modell** auf **Modelle laden** und wähle eins aus der Liste; die neuesten stehen oben. CON10ER fragt die Liste mit deinem Schlüssel beim Anbieter ab (`/v1/models`). Bietet der Anbieter keine Liste an, trägst du das Modell von Hand ein, so wie der Anbieter es nennt. Ohne Modell bleibt der Chat aus.
5. Trag den **API-Schlüssel** ein. Er wird verschlüsselt gespeichert und nie wieder angezeigt.

Modell-Anbieter in privaten Netzen, etwa ein eigener Proxy im LAN, erlaubst du mit `CON10ER_ASSISTANT_ALLOW_PRIVATE=true`.

## Mit dem Chat arbeiten {#nutzen}

- Stell Fragen zu deinen Hosts, Containern, Stacks, Scans, Jobs und Backups.
- Lass dir Bedienung erklären. Der Assistent sucht im Handbuch und nennt Quellen.
- Bitte um Änderungen. Unkritisches erledigt der Assistent sofort; für alles andere legt er einen **Plan** an, den du im Chat freigibst, siehe [Freigaben und Pläne](hb:assistent/freigaben). Wie selbständig er arbeitet, [stellst du ein](#selbstaendig).

Der Assistent fragt nicht, ob er nachsehen oder einen Plan erstellen soll: Er tut es. Zurück fragt er nur, wenn ihm eine Angabe fehlt, die er nicht selbst herausfinden kann. Ist ein Plan gelaufen, prüft er das Ergebnis von sich aus und berichtet kurz; dafür muss die Unterhaltung geöffnet sein.

Den Chat gibt es auch als Seitenleiste neben jeder Seite – mit derselben Unterhaltung, dem Kontext der Seite und Plänen, die du live mitverfolgst: [Der Assistent auf jeder Seite](hb:assistent/seitenleiste).

Frühere Unterhaltungen stehen mit Datum unter **Verlauf** neben dem Chat, auf dem Handy im Menü oben rechts. Ein Klick öffnet sie wieder; der Link in der Adresszeile führt später an dieselbe Stelle.

Über dem Antworttext siehst du, welche Werkzeuge der Assistent gelesen hat. Ein Klick zeigt die Ausgabe.

## Wie selbständig der Assistent arbeitet {#selbstaendig}

Das **Zahnrad** oben im Chat und in der Seitenleiste öffnet die KI-Einstellungen. Dort wählst du für dich eine Stufe:

- **Nur ansehen:** Er schaut nach und erklärt, ändert aber nichts und legt keine Pläne an.
- **Immer fragen:** Jede Änderung wird ein Plan, der erst nach einer Freigabe läuft.
- **Selbständig** (Standard): Unkritisches macht er sofort, alles andere bleibt ein Plan mit Freigabe.

Eine Stufe, die alles ohne Nachfrage erlaubt, gibt es nicht. Ob etwas unkritisch ist, entscheidet CON10ER nach einer festen Liste, nie das Sprachmodell. Ohne Nachfrage laufen nur:

| Aktion | Nur wenn |
|---|---|
| Image auf Schwachstellen prüfen | das Image schon auf dem Host liegt |
| Konfiguration, Secrets, Host, SBOM oder Kubernetes prüfen | die Prüfung nichts kostet, kein begrenztes Kontingent verbraucht und das Image schon auf dem Host liegt |
| Image erneut laden | der Host genau diese Adresse mit diesem Tag schon einmal geladen hat |
| Nach neuen Image-Versionen sehen | immer |
| Sicherung nach einer vorhandenen Richtlinie starten | die Richtlinie keine Container anhält und keine Befehle ausführt und in der letzten Stunde nicht schon lief |
| Container starten | er gestoppt ist |
| Nach einem Deploy prüfen, ob der Stack gesund ist | dabei nicht zurückgerollt wird |

Dazu kommt ein fester Ablauf: Eine **neue App unter einer neuen Adresse** richtet er allein ein, wenn du es für die DNS-Zone erlaubt hast. Die Bedingungen stehen unter [Eine App unter einer Domain einrichten lassen](hb:assistent/app-mit-domain#ohne-freigabe).

Enthält ein Plan auch nur einen anderen Schritt, wartet der ganze Plan auf deine Freigabe. Auch Wartungsfenster, das Tageslimit, das Vier-Augen-Prinzip und der Not-Aus gehen vor. Fehlt dir das Recht, solche Pläne freizugeben, läuft ebenfalls nichts ohne Nachfrage.

Was ohne Nachfrage lief, steht im Chat als Karte **Ohne Nachfrage ausgeführt** und im Audit-Log als selbständig durch den Assistenten, in deinem Auftrag. Die Stufe änderst nur du; der Assistent kann es nicht. Wie weit du gehen darfst, legt dein Mandant fest, siehe [Was darf der Assistent höchstens?](hb:assistent/einstellungen#rechte).

Diese Stufen gelten nur im eingebauten Chat. Über MCP, mit Tokens und im Fernsupport braucht jede Änderung eine Freigabe.

## Deine Rechte {#rechte}

Im Chat handelt der Assistent mit **deinen** Rechten, aber nie mit mehr, als die Rolle Assistent erlaubt. Die Rolle Assistent darf von Haus aus fast alles verwalten – Hosts, Container, Stacks, Backups, Zeitpläne, Git, Registries, Scan-Richtlinien, Benachrichtigungen, HTTPS und Updates –, aber nie Benutzer, Rollen, Tokens oder Anmeldeanbieter, kein Terminal und keine Dateien. Einschränken kannst du die Rolle unter **Einstellungen › Mandant › Benutzer & Rollen › Rollen**. Den Chat nutzen darf, wer `assistant:use` hat (Operator und Administrator). Unterhaltungen ohne Aktivität werden nach `CON10ER_ASSISTANT_RETENTION_DAYS` gelöscht.
