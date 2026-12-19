---
title: Secret-Scan
summary: Findet Passwörter, Tokens und private Schlüssel im Klartext – in Compose-Dateien, .env und Image-Ebenen –, ohne die Werte zu speichern.
order: 61
runtimes: [docker]
related: [schwachstellen/scanner-module, tresor/ueberblick, stacks/secrets-und-variablen, schwachstellen/ausnahmen]
open_in: /scans?tab=secrets
open_in_label: Schwachstellen › Secrets
keywords: [secret-scan, secrets, passwort im klartext, token, private key, privater schlüssel, aws key, github token, .env, fehlalarm, in tresor verschieben]
updated: 0.9.0
questions: Wie finde ich Passwörter im Klartext? | Speichert CON10ER die gefundenen Werte? | Wie verschiebe ich ein Passwort in den Tresor?
---

Der **Secret-Scan** sucht Geheimnisse, die im Klartext stehen. Er ist ein [Scanner-Modul](hb:schwachstellen/scanner-module).

## Was er prüft {#was}

- **compose.yaml und .env eines Stacks:** Variablen, deren Name auf ein Geheimnis deutet (`PASSWORD`, `SECRET`, `TOKEN`, `API_KEY` …) und die einen festen Wert haben, außerdem bekannte Formate überall in der Datei: private Schlüssel, AWS- und Google-Schlüssel, Tokens von GitHub, GitLab und Slack, Live-Schlüssel von Stripe, Passwörter in Adressen (`postgres://user:pass@…`). Verweise wie `${DB_PASSWORD}` oder `…_FILE` zählen nicht.
- **Image-Ebenen:** Trivy (dieselbe gepinnte Version wie beim Image-Scan) liest die Dateien aller Ebenen der Images eines Stacks oder eines einzelnen Images.

Bei jedem Deploy prüft das Modul die Stack-Dateien des Inhalts, der gerade deployt wird; was die Richtlinie dazu sagt, steht in [Scan-Richtlinien](hb:schwachstellen/richtlinien#module).

## Werte bleiben verdeckt {#verdeckt}

CON10ER speichert nie einen gefundenen Wert, sondern nur **Anfang, Ende und Länge** (`Som••••••••4!`, 12 Zeichen). Auch Exporte und der Assistent sehen nur diese Form.

## Beheben {#beheben}

- **In Tresor verschieben:** Bei einem Fund in compose.yaml oder .env legt CON10ER ein Secret des Stacks mit dem Wert an und ersetzt die Zeile durch `${NAME}`. Der Wert verlässt den Server dabei nicht. Gespeichert wird nur der Entwurf – deploye danach selbst. Ändere den Wert anschließend beim Anbieter: er stand im Klartext, auch in alten Revisionen.
- **Im Image:** Die Datei nicht mehr ins Image kopieren (z. B. `.dockerignore`), zur Laufzeit als Secret einbinden, das Image neu bauen und den Schlüssel erneuern.
- **Fehlalarm:** Ein Testschlüssel oder Beispielwert lässt sich als Fehlalarm markieren – mit Begründung und Ablaufdatum, im Audit-Log.

## Grenzen {#grenzen}

- Erkannt wird, was nach Name oder Format nach einem Geheimnis aussieht. Ein Passwort in einer Variablen mit neutralem Namen findet der Scan nicht.
- Images müssen auf dem Host liegen; fehlende Images nennt das Ergebnis.
