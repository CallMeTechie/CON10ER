---
title: Passwort vergessen
summary: Lokale Konten mit bestätigter E-Mail-Adresse setzen ihr Passwort über einen einmaligen Link selbst zurück.
order: 16
related: [zugriff/mein-konto, zugriff/zwei-faktor, zugriff/e-mail-benachrichtigungen]
open_in: /settings/profile
open_in_label: Profil & E-Mail
keywords: [passwort vergessen, zurücksetzen, reset, link, e-mail, gesperrt, anmeldung]
updated: 0.10.0
---

Auf der Anmeldeseite erscheint **Passwort vergessen?**, sobald ein Administrator unter Einstellungen › Server › E-Mail-Versand den Versand eingerichtet hat.

## So geht's {#ablauf}

1. Gib deine E-Mail-Adresse ein (während der Übergangszeit geht auch der alte Benutzername).
2. Gehört die Angabe zu einem **lokalen Konto mit bestätigter Adresse**, kommt ein Link. Er gilt **eine Stunde** und nur **einmal**; ein neuer Link macht ältere ungültig.
3. Lege über den Link ein neues Passwort fest. Danach sind **alle Sitzungen beendet**, und ein eingerichteter **zweiter Faktor** wird bei der nächsten Anmeldung wie gewohnt abgefragt.

Du bekommst zusätzlich einen Sicherheitshinweis per E-Mail. Jede Anforderung und jeder Reset steht im Audit-Log.

## Schutz vor Missbrauch {#schutz}

Die Antwort ist immer gleich – ob es das Konto gibt oder nicht. So lässt sich nicht herausfinden, welche Adressen es gibt. Dasselbe gilt für die Anmeldung: Sie meldet immer „E-Mail-Adresse oder Passwort ist falsch“. Anforderungen sind je Adresse und je Konto begrenzt (höchstens drei Links in kurzer Folge). Gespeichert wird nur ein Fingerabdruck des Links.

## Wenn kein Link kommt {#kein-link}

Prüfe den Spam-Ordner. Konten aus OIDC oder LDAP setzen ihr Passwort beim Anbieter zurück. Ohne bestätigte Adresse oder ohne eingerichteten Versand setzt ein Administrator das Passwort unter **Einstellungen › Mandant › Benutzer & Rollen › Benutzer** neu.
