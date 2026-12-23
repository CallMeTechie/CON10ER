---
title: Schwachstellen-Scans
summary: Images mit Grype oder Trivy auf bekannte Sicherheitslücken prüfen – einzeln, nach jedem Deploy oder per Zeitplan.
order: 10
runtimes: [docker]
related: [schwachstellen/funktionsweise, schwachstellen/scanner-wahl, schwachstellen/export, schwachstellen/richtlinien, schwachstellen/ausnahmen, betrieb/zeitplaene]
open_in: /scans
open_in_label: Schwachstellen
keywords: [scan, schwachstelle, cve, grype, trivy, sicherheitslücke, critical, high, befund, fix, scanner wählen, export, einordnung, nichts zu tun, jetzt handeln, ki-einschätzung]
updated: 0.12.0
questions: Muss ich nach einem Scan etwas tun? | Was sieht die KI von meinen Scans? | Welche kritischen Lücken haben meine Images? | Wie oft sollte ich scannen?
---

Ein **Scan** vergleicht die Pakete in einem Image mit Datenbanken bekannter Sicherheitslücken (CVEs). Das Ergebnis sind **Befunde** mit Schweregrad und, falls vorhanden, der Version mit Fix.

## So läuft ein Scan {#ablauf}

Der Scanner (Grype oder Trivy) läuft als kurzlebiger Container auf dem Host, auf dem das Image liegt. Das Image wird nicht übertragen. Die Datenbank des Scanners liegt in einem Cache-Volume, damit nicht jeder Scan alles neu lädt. Ausführlich, mit Beispiel und den kontaktierten Servern: [So funktioniert ein Schwachstellen-Scan](hb:schwachstellen/funktionsweise).

## Scans starten {#starten}

- **Einzeln:** im Image oder Container auf **Scannen** klicken. Im Dialog kannst du für diesen Scan Grype oder Trivy wählen; „Standard“ nimmt die Einstellung (siehe [Grype oder Trivy](hb:schwachstellen/scanner-wahl#reihenfolge)).
- **Nach jedem Deploy:** in den Scan-Einstellungen des Hosts „Nach Deploy scannen“ einschalten.
- **Regelmäßig:** mit einem Zeitplan vom Typ „Schwachstellen-Scan“, etwa nachts alle Images.

## Ergebnisse lesen {#ergebnisse}

Unter **Schwachstellen** siehst du die neuesten Ergebnisse je Image. Die Zahl in der Seitenleiste zählt kritische Lücken. Filter helfen: Mindestschwere, nur mit Fix, Suche nach CVE oder Paket. Wie du die Ergebnisseite liest und die Befunde als Markdown, JSON, CSV oder SARIF weitergibst, steht unter [Ergebnisse lesen, exportieren und beheben](hb:schwachstellen/export).

> [!TIPP]
> Konzentriere dich auf **Critical und High mit Fix**. Die behebst du meist mit einem neueren Image-Tag, siehe [Image-Updates](hb:schwachstellen/image-updates).

## Einordnung: Muss ich etwas tun? {#einordnung}

Oben auf jeder Ergebnisseite steht die **Einordnung**: „Nichts zu tun“, „Bald aktualisieren“ oder „Jetzt handeln“, dazu **Warum** und höchstens drei Schritte als **Empfehlung**. In der Liste der Scans siehst du das kurze Ergebnis in einer eigenen Spalte.

Sie kommt in zwei Schichten:

1. **Feste Regeln** antworten sofort und immer, auch ohne KI. Sie sehen auf Schweregrad, vorhandene Korrekturen, das Alter von Scan und Datenbank, ob ein Container mit dem Image läuft, ob er von außen erreichbar ist (Domain, offener Port oder Host-Netz) und ob es unter demselben Tag einen neueren Stand gibt.
2. **Die KI** erklärt das Ergebnis passend zu deinem Fall, wenn ein [KI-Zugang](hb:assistent/ueberblick) eingerichtet ist. Das passiert von allein, sobald jemand mit dem Recht `assistant:use` ein Ergebnis zum ersten Mal öffnet. Die Antwort wird gespeichert, alle weiteren Besucher sehen sie sofort. **Neu bewerten** fragt noch einmal.

Die Regeln für Images, die erste passende gilt:

| Lage | Ergebnis |
|---|---|
| Es gibt einen neueren Scan, und dieser Stand läuft nicht mehr | Neuerer Scan vorhanden |
| Container läuft, kritische Lücke mit Korrektur | **Jetzt handeln** |
| Container läuft, hohe Lücke mit Korrektur | Bald aktualisieren |
| Container läuft, kritische oder hohe Lücken, neuerer Stand des Images bekannt | Bald aktualisieren |
| Container läuft und ist von außen erreichbar, kritische Lücke ohne Korrektur | Bald prüfen |
| Der Container nutzt einen anderen Stand als den geprüften | Bald prüfen |
| Container läuft, Scan älter als 30 Tage oder Datenbank beim Scan älter als 14 Tage | Bald prüfen |
| Container steht, kritische Lücke mit Korrektur | Bald aktualisieren |
| Alles andere, zum Beispiel nur Lücken ohne Korrektur | Nichts zu tun |

Weiß CON10ER nicht, ob ein Container läuft oder erreichbar ist, nimmt es den ungünstigeren Fall an.

> [!HINWEIS]
> „Nichts zu tun“ heißt nicht, dass die Lücken harmlos sind. Es heißt: Heute gibt es nichts, was du einspielen kannst.

### Ausnahmen zählen nicht mit {#einordnung-ausnahmen}

Funde mit einer gültigen [Ausnahme](hb:schwachstellen/ausnahmen) zählen für die Einordnung nicht, weder in den Regeln noch bei der KI. Es gilt dieselbe Prüfung wie beim Deploy. Die Karte nennt es offen: „2 Funde sind durch eine Ausnahme ausgeklammert, gültig bis 31.01.2027.“ Das Datum ist das früheste, ab dem wieder ein Fund zählt. Die Zahlen oben und die Liste der Befunde zeigen weiter alles.

- **Mehrere Namen für ein Image:** Nutzen Container auf dem Host dasselbe Image unter verschiedenen Namen, etwa ein Stack über eine eigene Registry, braucht jeder Name eine Ausnahme. Sonst zählt der Fund weiter.
- **Neu, gelöscht oder abgelaufen:** Die Einordnung ändert sich sofort. Eine KI-Einschätzung gilt nur für genau die Ausnahmen, mit denen sie entstanden ist.

### Was die KI sieht und darf {#einordnung-ki}

- **Sie bekommt nur:** die Zahlen je Schweregrad, die höchstens 15 wichtigsten Funde zusammengefasst (Paket, Kennung, Titel), den Namen des Images, das Alter von Scan und Datenbank, ob der Container läuft und von außen erreichbar ist und ob es einen neueren Stand gibt. Nie: Secrets, Umgebungsvariablen, IP-Adressen, Hostnamen, Domains oder Personen.
- **Sie darf nichts schönreden:** Die Regeln sind die Untergrenze. Eine mildere Antwort verwirft CON10ER, ebenso Behauptungen wie „nicht ausnutzbar“, Links und Befehle. Dann bleibt die Einordnung nach festen Regeln stehen.
- **Verbrauch:** eine Anfrage je Scan und Sprache, und eine weitere, wenn sich die ausgeklammerten Funde ändern. Sie zählt zum KI-Zugang des Mandanten und zu seinem Monatslimit. Ist es erreicht, gelten die Regeln. Scans, die niemand öffnet, kosten nichts.
- **Ändert sich die Lage** (Container gestoppt, neuer Stand, jetzt von außen erreichbar), gelten wieder die Regeln, bis du **Neu bewerten** klickst.

Admins schalten die automatische Einordnung unter [Einstellungen › Mandant › Scanner › Scanner-Auswahl](app:/settings/tenant/scanning?tab=scanner) ab. Die Regeln und der Knopf **KI fragen** bleiben.

Ist etwas zu tun, öffnet **Mit Assistent beheben** den Assistenten mit einer vorbereiteten Frage. Abschicken musst du sie selbst.

## Gut zu wissen {#hinweise}

- Läuft der Agent mit `CON10ER_AGENT_DENY_PRIVILEGED=true`, scheitern Scans dort: Der Scanner braucht den Docker-Socket.
- Alte Ergebnisse werden nach `CON10ER_SCAN_RETENTION_DAYS` gelöscht, das neueste je Image bleibt.
