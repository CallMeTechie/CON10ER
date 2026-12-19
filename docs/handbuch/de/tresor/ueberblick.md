---
title: Der Tresor im Überblick
summary: Alle Zugangsdaten eines Mandanten an einem Ort – Tokens, Passwörter, SSH-Schlüssel, Git- und Registry-Zugänge. Werte sind nur schreibbar und niemand liest sie aus.
order: 10
related: [tresor/ki-github, tresor/erneuern, stacks/secrets-und-variablen#tresor, git/zugangsdaten, schwachstellen/registries]
open_in: /settings/tenant/tresor
open_in_label: Tresor
keywords: [tresor, vault, zugangsdaten, keystore, token, api-key, passwort, ssh-schlüssel, nur schreibbar, erlaubte ziele, ki-nutzung, mcp]
updated: 0.5.0
---

Der **Tresor** sammelt die Zugangsdaten deines Mandanten: API-Keys, Passwörter, SSH-Schlüssel, Git- und Registry-Zugänge. Stacks, Git-Quellen und Image-Pulls verweisen nur auf einen Eintrag. CON10ER setzt den Wert erst auf dem Server ein. [In CON10ER öffnen: Tresor](app:/settings/tenant/tresor)

## Werte sind nur schreibbar {#nur-schreibbar}

Du trägst einen Wert einmal ein. Danach zeigt CON10ER ihn nie wieder an – auch Administratoren nicht, auch nicht über die API. Du kannst ihn nur **ersetzen**. Gespeichert wird er mit dem Hauptschlüssel von CON10ER verschlüsselt; im Audit-Log und im Nutzungsprotokoll steht nie der Wert, nur wer ihn wofür benutzt hat.

## Arten von Einträgen {#arten}

| Art | Wert | Öffentliche Teile |
| --- | --- | --- |
| Token / API-Key | der Token | – |
| Benutzer + Passwort | das Passwort | Benutzername |
| SSH-Schlüssel | der private Schlüssel | öffentlicher Schlüssel, Host-Schlüssel |
| Registry-Zugang | Token oder Passwort | Registry-Host, Benutzer, CA, Nutzung für Pulls und Scans |
| Git-Zugang | Token (HTTPS) oder privater Schlüssel (SSH) | Benutzername, öffentlicher Schlüssel, Host-Schlüssel |
| Sonstiges Secret | beliebiger Wert | – |

Die Art legst du beim Anlegen fest; sie lässt sich danach nicht mehr ändern.

## Eintrag anlegen {#anlegen}

1. Öffne **Einstellungen › Mandant › Tresor** und klicke auf **Eintrag anlegen**.
2. Gib einen **Namen** ein, wähle die **Art** und beschreib den **Zweck** – den sieht später auch der Assistent.
3. Trag den **Wert** ein. Bei SSH lässt du CON10ER auf Wunsch ein Schlüsselpaar erzeugen.
4. Optional: **Läuft ab am** und **Erinnern** (siehe [Erneuern und Ablauf](hb:tresor/erneuern#ablauf)).
5. Leg die **erlaubten Ziele** fest und die **Nutzung durch KI**, dann **Eintrag speichern**.

## Erlaubte Ziele {#ziele}

Ziele sind Hosts oder Host:Port, etwa `api.github.com` oder `git.example.com:22`; `*.example.com` erlaubt alle Unterdomains. Ein Ziel ohne Port gilt für jeden Port. CON10ER schickt den Wert nur an diese Adressen, wenn **der Assistent oder MCP** ihn nutzt – jede andere Adresse wird blockiert und im Nutzungsprotokoll vermerkt.

> [!HINWEIS]
> In **Stacks** kommt ein Wert als Umgebungsvariable im Container an. Ab da kann CON10ER nicht mehr kontrollieren, wohin er geht – die Ziele gelten dort nicht. Ein Eintrag ohne Ziel heißt in der Liste „nur in Stacks“.

## Nutzung durch KI {#ki}

Pro Eintrag stellst du ein, ob der eingebaute Assistent und MCP-Verbindungen (z. B. Claude Code) ihn nutzen dürfen: **Aus**, **Nur lesen** oder **Lesen und schreiben**. Mit **Schreibaktionen brauchen Freigabe** wartet jede Schreibaktion, bis eine Person sie freigibt. Unter **Erlaubt für** wählst du, ob das für den eingebauten Assistenten, für MCP oder für beide gilt.

Der Assistent sieht nur Name, Art, Zweck und Ziele – nie den Wert. Er kann die Einträge mit `list_vault_entries` und `vault_read` lesen. Der **eingebaute** Assistent legt seit 0.8.0 auch Einträge an und speichert neue Werte (von CON10ER erzeugt oder von dir eingetragen) – immer als Plan, den du freigibst, und nur, wenn du selbst `vault:manage` hast. **Löschen** kann ein Eintrag nur ein Mensch; Ziele und KI-Nutzung ändert nur ein Mensch. Siehe [Tresor und Secrets im Assistenten](hb:assistent/seitenleiste#tresor).

Mit einem GitHub-Token liest der Assistent Repositories und Dateien und schlägt Pull Requests vor – Schritt für Schritt erklärt unter [GitHub-Token für den Assistenten](hb:tresor/ki-github). Jede Nutzung prüft genau diese Regeln und steht im Nutzungsprotokoll.

Einträge mit **Lesen und schreiben** lassen sich nicht in Stack-Secrets verwenden. So landet ein Schlüssel, mit dem die KI schreiben darf, nie in einem Container.

## Verwendung und Nutzungsprotokoll {#protokoll}

Die Seite eines Eintrags zeigt unter **Verwendet von** alle Stacks, deren Secrets oder Git-Quelle ihn nutzen, App-Kataloge und – bei Registry-Zugängen – Image-Pulls und Scans. Das **Nutzungsprotokoll** listet jede Nutzung: wann, wer (Person, Stack, CON10ER, Assistent, MCP), was und mit welchem Ergebnis (ok, blockiert, fehlgeschlagen). Abrufe von Git-Quellen und Image-Pulls stehen höchstens einmal pro Stunde darin. Einträge werden 180 Tage aufbewahrt.

## Mandanten und Rechte {#rechte}

Jeder Mandant hat seinen eigenen Tresor. `vault:read` zeigt die Einträge (ohne Werte), ihre Verwendung und das Protokoll; `vault:manage` erlaubt Anlegen, Ändern, Erneuern, Löschen und das Verwenden in Stack-Secrets. Wer bisher Git-Zugangsdaten sehen oder verwalten durfte, hat diese Rechte automatisch; die Rolle Assistent hat nur `vault:read` (im eingebauten Assistenten kommt für die Person, die `vault:manage` hat, das Speichern von Werten dazu – nie das Löschen).

## Was 0.5.0 übernommen hat {#uebernommen}

Beim Update auf 0.5.0 wurden alle **Git-Zugangsdaten** und **Registry-Zugangsdaten** zu Tresor-Einträgen – mit derselben ID und demselben verschlüsselten Wert. Stacks, App-Kataloge und Image-Pulls arbeiten unverändert weiter. Registry-Zugangsdaten galten vorher für die ganze Installation; jeder Mandant mit Hosts hat jetzt eine eigene Kopie. Übernommene Einträge haben keine Ziele und keine KI-Nutzung; das stellst du bei Bedarf ein.
