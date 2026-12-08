# CON10ER – Marke & Designvorgaben

> **CON10ER – Container management, simplified.**
> Quelle: Brand-Guideline und Logo-Set vom 08.12.2026 ([brand-guideline.webp](brand/brand-guideline.webp), [logo-set.webp](brand/logo-set.webp)).
> Dieses Dokument überträgt die Vorgaben in umsetzbare Regeln und Design-Tokens für die Weboberfläche.

![Brand-Guideline](brand/brand-guideline.webp)

---

## 1. Markenkern

**Konzept:** CON10ER ist eine moderne Plattform für Container- und Infrastrukturverwaltung.
Sie bringt Klarheit, Kontrolle und Einfachheit in den Betrieb von Containern, Stacks und Hosts.

**Positionierung**
- Zentrale Plattform für Container-Management
- Für DevOps, Admins, Entwickler und Teams
- Reduziert betriebliche Komplexität
- Vom Self-Hosting bis zur professionellen Umgebung

**Markenversprechen:** Deploy faster · Manage with control · Keep visibility · Run reliably

**Claim:** *Container management, simplified.*

---

## 2. Name & Schreibweise

- Immer **CON10ER**: Großbuchstaben, mit der Ziffernfolge „10“ (nicht „CONTAINER“, nicht „Con10er“).
- In der Wortmarke ist **„10“ in Cyan** hervorgehoben, der Rest in Anthrazit (hell) bzw. Weiß (dunkel).
- Monogramm/Kurzform: **C10** („C“ in Weiß, „10“ in Cyan).
- In technischen Bezeichnern klein: `con10er-server`, `con10er-agent`, Image `con10er/…`, Domain-/Pfadnamen `con10er`.

---

## 3. Logo-System

![Logo-Set](brand/logo-set.webp)

| Variante | Einsatz |
|---|---|
| **Primäre Wortmarke** | CON10ER allein, „10“ in Cyan |
| **Sekundär (Bildmarke + Wortmarke)** | Bildmarke, senkrechter Trennstrich, Wortmarke, optional Claim darunter |
| **Monochrom (Schwarz)** | Druck, Einfarbanwendungen; „10“ ohne Akzentfarbe |
| **Weiß auf Dunkel** | Auf Anthrazit-/Navy-Flächen; „10“ in Cyan |
| **App-Icon** | Abgerundetes Quadrat in Navy, Bildmarke + „C10“ bzw. nur Bildmarke (Favicon, Launcher) |
| **Monogramm** | „C10“ als kompakte Variante |

**Schutzzone:** Rundum mindestens **X** frei halten, wobei X der Höhe eines Container-Blocks der Bildmarke entspricht.

**Mindestgrößen:** Bildmarke + Wortmarke **≥ 120 px** breit, App-Icon **≥ 32 px**. Darunter nur App-Icon/Favicon verwenden.

**Nicht erlaubt:** verzerren, drehen, Farben außerhalb der Palette, Schatten/Effekte auf der Wortmarke, „10“ in anderer Farbe als Cyan (außer Monochrom).

> **Offener Punkt – Bildmarke:** Das Logo-Set zeigt **gestapelte Container-Blöcke** (2 + 1, einer in Cyan),
> die Brand-Guideline zeigt **geschichtete blaue Ebenen** (Stack-Symbol mit Verlauf).
> Bitte eine Variante als verbindliches Hauptlogo festlegen. Bis dahin nutzt die Oberfläche die **Container-Blöcke** aus dem Logo-Set,
> weil dort Schutzzone, Mindestgrößen und alle Farbvarianten definiert sind.
>
> Für die Umsetzung werden **Vektordateien (SVG)** aller Varianten benötigt; die vorliegenden Dateien sind Rasterbilder.

---

## 4. Farben

| Name | Hex | Rolle |
|---|---|---|
| **Primary Blue** | `#1F4B99` | Markenfarbe, Vertrauen, Stabilität – primäre Buttons, Links, aktive Navigation |
| **Cyan** | `#22C1F1` | Akzent, Technologie, Dynamik – „10“ im Logo, Hervorhebungen, Fokus-Ring, Diagramme |
| **Anthracite** | `#101828` | Hauptfarbe für dunkle Hintergründe und Text auf hellem Grund |
| **Light Gray** | `#F8FAFC` | Flächen, Ruhe, Lesbarkeit – heller Seitenhintergrund |
| **Mint** | `#2DD4BF` | Erfolg, Aktivität – Status „running“, „healthy“, Erfolgsmeldungen |

### Barrierefreiheit (WCAG 2.2 AA)

| Kombination | Kontrast ca. | Verwendung |
|---|---|---|
| Anthracite auf Light Gray | 17 : 1 | ✅ Fließtext |
| Primary Blue auf Weiß | 8,3 : 1 | ✅ Text, Links, Buttons |
| Weiß auf Primary Blue | 8,3 : 1 | ✅ Button-Beschriftung |
| Cyan auf Anthracite | 8,4 : 1 | ✅ Akzenttext im Dark Mode |
| Mint auf Anthracite | 9,5 : 1 | ✅ Status im Dark Mode |
| Cyan auf Weiß | 2,1 : 1 | ⚠️ **nicht für Text**, nur Flächen/Icons ≥ 24 px mit Begleittext |
| Mint auf Weiß | 1,9 : 1 | ⚠️ **nicht für Text**, nur Punkte/Badges mit dunkler Schrift |

Im hellen Modus werden Cyan und Mint daher nur als Fläche, Rand oder Statuspunkt verwendet, Text darauf in Anthrazit.

### Ergänzungen (in der Guideline nicht definiert – Vorschlag)

Für eine Docker-Oberfläche fehlen Warn- und Fehlerfarben. Vorschlag, abgestimmt auf die Palette:

| Name | Hex | Rolle |
|---|---|---|
| Amber | `#F59E0B` | Warnung, „restarting“, „unhealthy“, Updates verfügbar |
| Red | `#EF4444` | Fehler, „exited“ mit Fehlercode, kritische CVEs, destruktive Aktionen |
| Slate (Neutraltöne) | `#1E293B` … `#E2E8F0` | Ränder, Karten im Dark Mode, sekundärer Text |

---

## 5. Typografie

| Schrift | Einsatz | Schnitte |
|---|---|---|
| **Montserrat** (Display) | Überschriften, Claims, Markenkommunikation | Bold / SemiBold |
| **Inter** (UI) | Benutzeroberfläche, Fließtext, Labels | Regular / Medium / SemiBold |
| *Monospace (Ergänzung)* | Logs, Terminal, YAML-Editor, IDs | JetBrains Mono |

Beide Schriften stehen unter der SIL Open Font License und werden **selbst gehostet** ausgeliefert (keine Google-Fonts-Einbindung, Datenschutz).

**Hierarchie (Beispiele aus der Guideline)**

| Stufe | Beispiel | Schrift |
|---|---|---|
| H1 | Container management | Montserrat Bold |
| H2 | Deploy. Manage. Control. | Montserrat SemiBold |
| H3 | All your containers in one place. | Inter SemiBold |
| Body | A modern platform for container operations. | Inter Regular |

In der Anwendung selbst wird Montserrat sparsam genutzt (Seitentitel, Kennzahlen im Dashboard); Tabellen, Formulare und Navigation verwenden Inter.

---

## 6. Abstände & Layout

**Grundraster: 8 px.**

| Token | Wert | Verwendung |
|---|---|---|
| `space-1` | 8 px | Grundraster |
| `space-2` | 16 px | Kleine Abstände, z. B. innerhalb von Karten |
| `space-3` | 24 px | Standard-Abstände, z. B. zwischen Sektionen |
| `space-4` | 32 px | Große Abstände, z. B. Block-Trennung |
| `space-6` | 48 px | Hero-/Seitenabstände |

**Layout-Prinzipien:** klare, modulare Struktur · großzügiger Weißraum · konsistente Ausrichtung ·
kartenbasierte Informationsdarstellung · skalierbar für Web und Mobile.

---

## 7. Designsprache & Bildwelt

**Motive:** Modular Stacks · Container Blocks · Flexible Grid · Connected Infrastructure · Hosts & Nodes.

**Bildwelt:** abstrakte, technische Visuals; Container-, Stack- und Grid-Motive; klare, moderne 3D-Illustrationen;
Fokus auf Kontrolle, Struktur, Übersicht. **Keine Stockfotos oder generischen Motive.**

**Icons:** Linien-Icons mit gleichmäßiger Strichstärke (z. B. Lucide), passend zu den Symbolen der Guideline.

---

## 8. UI-Richtung

Aus dem UI-Beispiel der Guideline:

- **Dunkles Standard-Theme** in Anthrazit/Navy, heller Modus als Alternative.
- **Linke Seitenleiste** mit Logo oben und den Bereichen Dashboard, Containers, Stacks, Hosts, Networks, Volumes (weitere: Images, Backups, Schedules, Audit, Settings).
- **Dashboard** mit Kennzahl-Karten (Containers, Stacks, Hosts), Container-Status als Fortschrittsbalken (Mint = running, Grau = stopped) und kleinen Diagrammen in Blau/Cyan.
- Aktive Navigation mit Primary-Blue-Hintergrund bzw. Cyan-Akzentlinie.
- Karten mit leicht abgerundeten Ecken (12 px), dezenter Rand statt starker Schatten.

---

## 9. Design-Tokens (Tailwind 4)

```css
@theme {
  --color-brand-blue: #1F4B99;
  --color-brand-cyan: #22C1F1;
  --color-brand-anthracite: #101828;
  --color-brand-light: #F8FAFC;
  --color-brand-mint: #2DD4BF;

  /* Ergänzungen (Vorschlag) */
  --color-status-warning: #F59E0B;
  --color-status-danger: #EF4444;

  --font-display: "Montserrat", ui-sans-serif, system-ui, sans-serif;
  --font-sans: "Inter", ui-sans-serif, system-ui, sans-serif;
  --font-mono: "JetBrains Mono", ui-monospace, monospace;

  --spacing: 0.5rem;   /* 8-px-Raster: p-1 = 8 px, p-2 = 16 px, p-3 = 24 px … */
  --radius-card: 0.75rem;
}
```

**Statuszuordnung Container**

| Docker-Status | Farbe |
|---|---|
| running / healthy | Mint |
| created / paused | Cyan |
| restarting / unhealthy | Amber |
| exited (≠ 0) / dead | Red |
| exited (0) / stopped | Slate |
