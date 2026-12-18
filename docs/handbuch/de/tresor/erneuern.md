---
title: Werte erneuern und Ablauf
summary: Ersetze einen Wert im Tresor und starte die betroffenen Stacks gleich neu. CON10ER erinnert dich, bevor ein Eintrag abläuft.
order: 20
related: [tresor/ueberblick, stacks/secrets-und-variablen#tresor, betrieb/benachrichtigungen]
open_in: /settings/tenant/tresor
open_in_label: Tresor
keywords: [erneuern, rotieren, rotation, neuer wert, neustart, ablauf, abgelaufen, erinnerung, vault.expiring, ungenutzt]
updated: 0.5.0
---

## Wert erneuern {#erneuern}

1. Öffne den Eintrag und klicke auf **Wert erneuern**.
2. Trag den neuen Wert ein und optional ein neues Ablaufdatum. Bei bekannten Formaten (Stripe, GitHub, GitLab …) bestätigt CON10ER, dass der Wert passt.
3. Unter **Diese Stacks nutzen den Wert** stehen alle Stacks, deren Secrets auf den Eintrag verweisen, mit Host, betroffenen Diensten und Zustand.
4. **Nur speichern** ersetzt den Wert. **Speichern und jetzt neu starten** erstellt zusätzlich die Container der gewählten Stacks neu – nur die Dienste, die den Wert nutzen.

Bis zum Neustart arbeiten die Container mit dem alten Wert weiter. Lösch den alten Wert beim Anbieter erst, wenn alles läuft.

Git-Quellen nutzen den neuen Wert beim nächsten Abruf, Image-Pulls sofort – dafür ist kein Neustart nötig.

## Neuer Wert im Stack {#neustart}

Hat ein Eintrag nach dem letzten Deploy einen neuen Wert bekommen, zeigt der Tab **Secrets** des Stacks einen Hinweis „… hat einen neuen Wert“ mit den betroffenen Diensten. **Jetzt neu starten** erstellt diese Dienste neu (wie die Aktion „Neu erstellen“), **Später** blendet den Hinweis aus. Dafür brauchst du `stack:deploy`; ist für den Host das Vier-Augen-Prinzip für Deploys aktiv, wird daraus eine Freigabe-Anfrage.

## Ablauf und Erinnerung {#ablauf}

Trag bei Tokens mit Ablaufdatum **Läuft ab am** ein und wähle **Erinnern** (3, 7, 14 oder 30 Tage vorher). Der Tresor zeigt dann:

- **läuft in N Tagen ab**, sobald das Datum näher als die Erinnerung (mindestens 30 Tage) ist,
- **abgelaufen** nach dem Datum,
- **seit N Tagen ungenutzt** für Einträge ohne Ablaufdatum, die 60 Tage niemand genutzt hat und die nirgends verwendet werden.

Zum Erinnerungszeitpunkt sendet CON10ER einmal das Ereignis `vault.expiring`: an die Benachrichtigungskanäle, deren Regeln es abonnieren, und per E-Mail an alle mit `vault:manage`, die im Profil die Erinnerung an ablaufende Zertifikate eingeschaltet haben. Ein neues Ablaufdatum stellt die Erinnerung neu. Abgelaufene Einträge nutzen Stacks und Git-Quellen weiter (das Protokoll vermerkt es); der Assistent und MCP dürfen sie nicht mehr nutzen.
