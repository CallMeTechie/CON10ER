---
title: Eine App unter einer Domain einrichten lassen
summary: Ein Satz genügt. Der Assistent legt die Subdomain beim DNS-Anbieter an, wählt den Port, installiert die App, holt das Zertifikat und prüft, ob sie antwortet.
order: 16
related: [assistent/chat, app-vorlagen/installieren, dns/weg-waehlen]
keywords: [app, subdomain, domain, dns, ovh, dienstkonto, a-record, aaaa, port, installieren, automatisch, assistent, zertifikat, ohne freigabe, selbständig]
updated: 0.14.0
questions: Kann der Assistent eine App unter einer Subdomain einrichten? | Legt der Assistent DNS-Einträge bei OVH an? | Warum fragt der Assistent bei einer neuen App nach einer Freigabe?
---

Schreib dem Assistenten, welche App du unter welcher Adresse haben willst, zum Beispiel: „Ich möchte Nextcloud unter cloud.example.de erreichen.“ Den Rest erledigt er in einem Durchgang.

## Was er tut {#ablauf}

1. **Subdomain anlegen.** Er setzt beim DNS-Anbieter der Zone einen A- und einen AAAA-Eintrag mit CON10ER als Ziel und wartet, bis die Nameserver sie ausliefern. Zeigt der Name schon auf CON10ER, etwa über einen Wildcard-Eintrag, entfällt der Schritt.
2. **App installieren.** Er nimmt die Vorlage aus dem Katalog, wählt Stack-Namen und freie Ports, erzeugt die Passwörter und legt Route und Zertifikat an. Gibt es ein Backup-Ziel und empfiehlt die Vorlage eine Sicherung, richtet er sie mit ein.
3. **Adresse prüfen.** Er wartet, bis die App mit gültigem Zertifikat antwortet, und nennt dir die Adresse. Klappt etwas nicht, sagt er, woran es liegt.

Fehlt eine Angabe, die nur du kennst, fragt er danach. Passwörter bekommt das Sprachmodell nie zu sehen. CON10ER zeigt sie dir verdeckt im Feld **Zugang** der Karte im Chat, zusammen mit Adresse und DNS-Einträgen, siehe [Zugang zur App](hb:assistent/seitenleiste#zugang). Sie stehen auch auf der Seite des Stacks unter **Secrets**.

Manche Apps lassen ihren ersten Besucher das Administratorkonto anlegen. Solche Apps liegen hinter der Anmeldung von CON10ER, bis du das getan und auf der Seite des Stacks **Einrichtung fertig, für alle öffnen** gewählt hast.

## Einmal vorbereiten {#vorbereiten}

- **Zugang zum DNS-Anbieter:** Trag ihn unter **Domains › DNS & Zertifikate** ein, bei OVH am einfachsten mit einem Dienstkonto. Ohne Zugang nennt dir der Plan die Einträge, die du selbst setzt. CON10ER prüft sie laufend und macht weiter, sobald sie sichtbar sind.
- **Eingang:** CON10ER muss unter **Domains › Eingang** seine öffentliche Adresse kennen.
- **Rechte:** Du brauchst die Rechte, Stacks zu bearbeiten und zu deployen, Domains zu verwalten und für Schritt 1 `dns:manage`. In der Rolle Administrator sind alle enthalten, in der Rolle Operator fehlt `dns:manage`.

## Ohne Freigabe {#ohne-freigabe}

Sonst zeigt der Assistent einen Plan, den du mit einem Klick freigibst. Ohne Rückfrage läuft er nur, wenn alles davon zutrifft:

- An der DNS-Zone ist **Assistent darf hier selbständig Adressen anlegen** eingeschaltet. Das kann nur ein Mensch, nicht der Assistent.
- Du hast die Domain selbst in den Chat geschrieben, und dein Assistent arbeitet in der Stufe **Selbständig**.
- Die Adresse ist neu: Kein Eintrag wird ersetzt, keine andere Route nutzt sie.
- Die App stammt aus dem offiziellen, signierten Katalog. Bei einer App von außerhalb, etwa aus einem GitHub-Repository, darf der Container keinen Zugriff auf den Server verlangen.
- Kein Vier-Augen-Prinzip für Deploys und kein Wartungsfenster steht dem entgegen.

Alle Regeln stehen unter [Wie selbständig der Assistent arbeitet](hb:assistent/chat#selbstaendig).

> [!HINWEIS]
> Löschst du den Stack später, bleiben die DNS-Einträge beim Anbieter stehen. Entferne sie dort, wenn du sie nicht mehr brauchst.
