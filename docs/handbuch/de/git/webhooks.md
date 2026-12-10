---
title: Webhooks
summary: Lass GitHub, GitLab, Gitea oder Forgejo jeden Push sofort an CON10ER melden – signiert und gegen Wiederholung geschützt.
order: 30
related: [git/stacks-aus-git, betrieb/reverse-proxy]
keywords: [webhook, push, github, gitlab, gitea, forgejo, secret, signatur, hmac]
updated: 0.2.0
---

Mit einem Webhook muss CON10ER nicht regelmäßig nachfragen: Der Git-Host meldet jeden Push sofort.

## Webhook einrichten {#einrichten}

1. Öffne den Stack, Reiter **Git**, und klicke unter **Webhook** auf **Secret erzeugen**.
2. Kopiere **Webhook-URL** und **Secret**. Das Secret siehst du nur einmal.
3. Lege beim Git-Host einen Webhook mit Inhaltstyp JSON an und trag das Secret ein (siehe unten).
4. Pushe einen Commit. Der Stand landet im Entwurf, mit **Automatisch deployen** auch auf dem Host.

- **GitHub, Gitea, Forgejo:** Secret als Signatur-Schlüssel („Secret“) eintragen.
- **GitLab:** Secret als „Secret token“ eintragen.

Die URL hat die Form `<CON10ER_PUBLIC_URL>/hooks/git/<stack-id>`. Der Git-Host muss sie erreichen können.

## Was CON10ER prüft {#pruefung}

- Die Signatur jeder Zustellung.
- Den Branch oder Tag: Pushes auf andere werden ignoriert.
- Wiederholungen: Jede Zustellung wird nur einmal angenommen.

Eigene Skripte signieren mit `X-Con10er-Timestamp` und `X-Con10er-Signature: sha256=<HMAC>` über `<timestamp>.<body>`.

> [!TIPP]
> Läuft CON10ER nur im Heimnetz, erreicht GitHub den Webhook nicht. Nutze dann **Regelmäßig prüfen**.
