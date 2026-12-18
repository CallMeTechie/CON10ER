---
title: Dienstkonten und API-Tokens
summary: Programme, Skripte und KI-Assistenten melden sich mit API-Tokens an. Dienstkonten sind Konten nur für Programme, mit eigener Rolle.
order: 20
related: [mcp/einrichten, mcp/rest-api, zugriff/benutzer-und-rollen]
open_in: /settings/tenant/users?tab=service-accounts
open_in_label: Benutzer & Rollen › Dienstkonten
keywords: [dienstkonto, service account, api-token, token, c10t, bearer, automatisierung, ablauf, rechte einschränken]
updated: 0.4.3
---

Ein **Dienstkonto** ist ein Benutzer nur für Programme. Es hat kein Passwort und meldet sich nur mit **API-Tokens** an. So siehst du im Audit-Log genau, welches Programm was getan hat.

## Dienstkonto anlegen {#anlegen}

1. Öffne **Einstellungen › Mandant › Benutzer & Rollen › Dienstkonten** und lege ein Konto an, etwa `backup-skript` oder `claude-code`. [In CON10ER öffnen: Dienstkonten](app:/settings/tenant/users?tab=service-accounts)
2. Wähle die Rolle. Für KI-Assistenten nimm die Rolle **Assistent**.
3. Erzeuge ein **Token**. Optional mit Ablaufdatum und auf einzelne Rechte beschränkt.
4. Kopiere das Token sofort. CON10ER zeigt es nur einmal und speichert nur einen Hash.

## Token verwenden {#verwenden}

Tokens beginnen mit `c10t_` und werden im Header mitgeschickt:

```bash Terminal
curl -H "Authorization: Bearer c10t_…" https://con10er.example.com/api/v1/environments
```

Wie du ein Token sicher auf einem Server ablegst und damit deployst, zeigt Schritt für Schritt [API-Token für Automatisierung anlegen und sicher auf dem Server ablegen](hb:zugriff/api-token-automatisierung).

## Tokens verwalten {#verwalten}

Unter **Einstellungen › Mandant › Benutzer & Rollen › API-Tokens** siehst du alle Tokens mit letzter Nutzung und Ablauf. Widerrufe Tokens, die du nicht mehr brauchst. Persönliche Tokens für dein eigenes Konto findest du unter **Einstellungen › Persönlich › Meine API-Zugänge**. Für Programme sind Dienstkonten besser, weil sie nicht an eine Person gebunden sind.

> [!ACHTUNG]
> Ein Token ist ein Passwort. Lege es nie in ein Git-Repository und gib Tokens ein Ablaufdatum.

Verwalten darf, wer `token:manage` hat.
