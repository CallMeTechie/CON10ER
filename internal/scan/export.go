package scan

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// ExportSchemaVersion names the layout of the JSON export. It changes only
// with incompatible changes; new fields may appear at any time.
const ExportSchemaVersion = "con10er.scan-export/v1"

// ExportMeta describes the scan run of an export.
type ExportMeta struct {
	ScanID         string
	Image          string
	ImageID        string
	ImageDigest    string
	Host           string
	Scanner        string
	ScannerVersion string
	ScannerImage   string
	DBVersion      string
	StartedAt      time.Time
	// Summary covers every finding of the run, also when the export is filtered.
	Summary Summary
	// Filter describes the selection in words ("" = every finding).
	Filter string
	// Generator is the product and version that wrote the export ("CON10ER 0.7.2").
	Generator   string
	GeneratedAt time.Time
	// Lang is "de" (default) or "en".
	Lang string
	// Assessment is the finished section "Einordnung" ("" = none).
	Assessment string
}

func (m ExportMeta) en() bool { return m.Lang == "en" }

// Remediation is the suggested fix for one package in one version at one
// place in the image, with the findings it resolves.
type Remediation struct {
	PkgName          string
	PkgType          string
	InstalledVersion string
	Location         string
	// FixedVersion is the smallest version that fixes every finding of the
	// group ("" if at least one has no known fix).
	FixedVersion string
	Severity     Severity
	VulnIDs      []string
	Hint         string
	Command      string
}

// ScannerName is the display name of a scanner ("Grype", "Trivy").
func ScannerName(s string) string {
	switch s {
	case Grype:
		return "Grype"
	case Trivy:
		return "Trivy"
	}
	return s
}

// SeverityLabel is the display name of a severity in lang.
func SeverityLabel(s Severity, lang string) string {
	de := map[Severity]string{SeverityCritical: "Kritisch", SeverityHigh: "Hoch", SeverityMedium: "Mittel",
		SeverityLow: "Niedrig", SeverityNegligible: "Vernachlässigbar", SeverityUnknown: "Unbekannt"}
	en := map[Severity]string{SeverityCritical: "Critical", SeverityHigh: "High", SeverityMedium: "Medium",
		SeverityLow: "Low", SeverityNegligible: "Negligible", SeverityUnknown: "Unknown"}
	if lang == "en" {
		return en[s]
	}
	return de[s]
}

// severitiesDesc lists the severities from critical to unknown.
var severitiesDesc = []Severity{SeverityCritical, SeverityHigh, SeverityMedium, SeverityLow, SeverityNegligible, SeverityUnknown}

func (c Counts) get(s Severity) int {
	switch s {
	case SeverityCritical:
		return c.Critical
	case SeverityHigh:
		return c.High
	case SeverityMedium:
		return c.Medium
	case SeverityLow:
		return c.Low
	case SeverityNegligible:
		return c.Negligible
	}
	return c.Unknown
}

// --- versions ----------------------------------------------------------------

var (
	versionNumRe   = regexp.MustCompile(`\d+`)
	versionTokenRe = regexp.MustCompile(`\d+|[A-Za-z]+`)
)

// versionKey returns the numbers of a version ("go1.27.4" → 1, 27, 4) to
// tell its release line.
func versionKey(v string) []int {
	v = strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(v), "go"), "v")
	var out []int
	for _, n := range versionNumRe.FindAllString(v, 8) {
		i, err := strconv.Atoi(n)
		if err != nil {
			i = 0
		}
		out = append(out, i)
	}
	return out
}

// compareVersions orders versions roughly like the package managers do:
// number runs numerically, letter runs alphabetically ("2026b" < "2026c",
// "1.9" < "1.10"). It is good enough to pick the highest of several fixes.
func compareVersions(a, b string) int {
	ta := versionTokenRe.FindAllString(strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(a), "go"), "v"), -1)
	tb := versionTokenRe.FindAllString(strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(b), "go"), "v"), -1)
	for i := 0; i < len(ta) && i < len(tb); i++ {
		na, ea := strconv.Atoi(ta[i])
		nb, eb := strconv.Atoi(tb[i])
		var c int
		switch {
		case ea == nil && eb == nil:
			c = cmp.Compare(na, nb)
		case ea == nil: // a number sorts after letters ("1.0" > "1.rc")
			c = 1
		case eb == nil:
			c = -1
		default:
			c = strings.Compare(ta[i], tb[i])
		}
		if c != 0 {
			return c
		}
	}
	return cmp.Compare(len(ta), len(tb))
}

// bestFix picks the fixed version that suits installed: Go and many
// ecosystems fix several release lines at once ("1.26.12, 1.27.5"), and the
// right one is the line of the installed version (go1.27.4 → 1.27.5).
// Otherwise the smallest fixed version above installed, else the highest.
func bestFix(installed, fixed string) string {
	var cands []string
	for v := range strings.SplitSeq(fixed, ",") {
		if v = strings.TrimSpace(v); v != "" {
			cands = append(cands, v)
		}
	}
	if len(cands) == 0 {
		return ""
	}
	slices.SortFunc(cands, compareVersions)
	ik := versionKey(installed)
	if len(ik) >= 2 {
		for _, c := range cands {
			ck := versionKey(c)
			if len(ck) >= 2 && ck[0] == ik[0] && ck[1] == ik[1] && compareVersions(c, installed) > 0 {
				return c
			}
		}
	}
	for _, c := range cands {
		if compareVersions(c, installed) > 0 {
			return c
		}
	}
	return cands[len(cands)-1]
}

// --- remediation ------------------------------------------------------------

func isGoModule(pkgType string) bool {
	return pkgType == "go-module" || pkgType == "gobinary" || pkgType == "gomod"
}

func isOSPackage(pkgType string) bool {
	switch pkgType {
	case "deb", "apk", "rpm", "debian", "ubuntu", "alpine", "redhat", "centos", "rocky", "alma", "amazon",
		"oracle", "photon", "suse", "opensuse", "opensuse.leap", "sles", "wolfi", "chainguard", "mariner", "azurelinux":
		return true
	}
	return false
}

// withV adds the "v" that Go module versions carry ("0.64.0" → "v0.64.0").
func withV(v string) string {
	if v == "" || strings.HasPrefix(v, "v") {
		return v
	}
	return "v" + v
}

// Remediations groups findings by package, installed version and location
// and suggests a fix for each group, most severe first.
func Remediations(findings []Finding, lang string) []Remediation {
	type key struct{ name, typ, ver, loc string }
	idx := map[key]int{}
	var out []Remediation
	noFix := map[int]bool{}
	for _, f := range findings {
		k := key{f.PkgName, f.PkgType, f.InstalledVersion, f.Location}
		i, ok := idx[k]
		if !ok {
			i = len(out)
			idx[k] = i
			out = append(out, Remediation{PkgName: f.PkgName, PkgType: f.PkgType, InstalledVersion: f.InstalledVersion,
				Location: f.Location, Severity: f.Severity})
		}
		r := &out[i]
		if f.Severity.Rank() > r.Severity.Rank() {
			r.Severity = f.Severity
		}
		if !slices.Contains(r.VulnIDs, f.VulnID) {
			r.VulnIDs = append(r.VulnIDs, f.VulnID)
		}
		fix := bestFix(f.InstalledVersion, f.FixedVersion)
		switch {
		case fix == "":
			noFix[i] = true
		case r.FixedVersion == "" || compareVersions(fix, r.FixedVersion) > 0:
			r.FixedVersion = fix
		}
	}
	for i := range out {
		r := &out[i]
		if noFix[i] {
			r.FixedVersion = ""
		}
		slices.Sort(r.VulnIDs)
		r.Hint, r.Command = remediationHint(*r, lang)
	}
	slices.SortStableFunc(out, func(a, b Remediation) int {
		return cmp.Or(
			cmp.Compare(b.Severity.Rank(), a.Severity.Rank()),
			cmp.Compare(len(b.VulnIDs), len(a.VulnIDs)),
			cmp.Compare(a.PkgName, b.PkgName),
			cmp.Compare(a.Location, b.Location),
		)
	})
	return out
}

// remediationHint returns the suggested fix of a group and a typical
// command, in lang.
func remediationHint(r Remediation, lang string) (string, string) {
	en := lang == "en"
	t := func(de, e string) string {
		if en {
			return e
		}
		return de
	}
	if r.FixedVersion == "" {
		return t("Für mindestens einen Befund ist noch keine korrigierte Version bekannt. Risiko bewerten, das Paket wenn möglich entfernen "+
			"oder ersetzen, die Quelle (Hersteller, Distribution) beobachten und eine befristete Ausnahme dokumentieren.",
			"At least one finding has no fixed version yet. Assess the risk, remove or replace the package if possible, "+
				"watch the upstream project or distribution and document a time-limited exception."), ""
	}
	fix := r.FixedVersion
	loc := ""
	if r.Location != "" {
		loc = " (in " + r.Location + ")"
	}
	switch {
	case isGoModule(r.PkgType) && r.PkgName == "stdlib":
		ver := strings.TrimPrefix(strings.TrimPrefix(fix, "go"), "v")
		inst := strings.TrimPrefix(strings.TrimPrefix(r.InstalledVersion, "go"), "v")
		return t(fmt.Sprintf("Das Go-Binary%s wurde mit Go %s gebaut. Mit Go ≥ %s neu bauen: in go.mod `toolchain go%s` setzen bzw. das Build-Image "+
				"auf `golang:%s` anheben (oder die Go-Version in CI). Ist es ein fremdes Programm, auf eine Version aktualisieren, die mit Go ≥ %s gebaut ist.",
				loc, inst, ver, ver, ver, ver),
				fmt.Sprintf("The Go binary%s was built with Go %s. Rebuild it with Go ≥ %s: set `toolchain go%s` in go.mod or raise the build image "+
					"to `golang:%s` (or the Go version in CI). If it is a third-party program, update to a release built with Go ≥ %s.",
					loc, inst, ver, ver, ver, ver)),
			"go get toolchain@go" + ver
	case isGoModule(r.PkgType):
		cmdline := "go get " + r.PkgName + "@" + withV(fix) + " && go mod tidy"
		return t(fmt.Sprintf("Go-Modul %s%s von %s auf ≥ %s anheben und neu bauen. Ist das Binary ein fremdes Programm, auf eine Version aktualisieren, "+
				"die das Modul in dieser Version enthält.", r.PkgName, loc, r.InstalledVersion, withV(fix)),
				fmt.Sprintf("Raise the Go module %s%s from %s to ≥ %s and rebuild. If the binary is a third-party program, update to a release "+
					"that contains this module version.", r.PkgName, loc, r.InstalledVersion, withV(fix))),
			cmdline
	case r.PkgType == "npm" || r.PkgType == "node-pkg" || r.PkgType == "yarn" || r.PkgType == "pnpm":
		return t(fmt.Sprintf("npm-Paket %s%s auf ≥ %s aktualisieren (direkt oder über das Paket, das es mitbringt; `npm ls %s` zeigt den Weg), "+
				"Lockfile committen und das Image neu bauen.", r.PkgName, loc, fix, r.PkgName),
				fmt.Sprintf("Update the npm package %s%s to ≥ %s (directly or through the package that pulls it in; `npm ls %s` shows the path), "+
					"commit the lock file and rebuild the image.", r.PkgName, loc, fix, r.PkgName)),
			"npm install " + r.PkgName + "@" + fix
	case r.PkgType == "python" || r.PkgType == "python-pkg" || r.PkgType == "pip" || r.PkgType == "pipenv" || r.PkgType == "poetry":
		return t(fmt.Sprintf("Python-Paket %s%s auf ≥ %s anheben (requirements.txt, pyproject.toml oder Lockfile) und das Image neu bauen.", r.PkgName, loc, fix),
				fmt.Sprintf("Raise the Python package %s%s to ≥ %s (requirements.txt, pyproject.toml or lock file) and rebuild the image.", r.PkgName, loc, fix)),
			"pip install '" + r.PkgName + ">=" + fix + "'"
	case r.PkgType == "java-archive" || r.PkgType == "jar" || r.PkgType == "pom" || r.PkgType == "gradle":
		return t(fmt.Sprintf("Java-Abhängigkeit %s%s auf ≥ %s anheben (pom.xml oder build.gradle) und neu bauen.", r.PkgName, loc, fix),
			fmt.Sprintf("Raise the Java dependency %s%s to ≥ %s (pom.xml or build.gradle) and rebuild.", r.PkgName, loc, fix)), ""
	case isOSPackage(r.PkgType):
		return t(fmt.Sprintf("Systempaket %s (%s) ist in %s behoben. Das Image mit aktuellem Basis-Image neu bauen (`docker build --pull`) oder "+
				"ein neueres Basis-Image wählen; nur wenn das nicht geht, das Paket im Dockerfile aktualisieren.", r.PkgName, r.PkgType, fix),
				fmt.Sprintf("The system package %s (%s) is fixed in %s. Rebuild the image on a current base image (`docker build --pull`) or "+
					"choose a newer base image; only if that is not possible, upgrade the package in the Dockerfile.", r.PkgName, r.PkgType, fix)),
			"docker build --pull ."
	}
	return t(fmt.Sprintf("Paket %s (%s)%s von %s auf ≥ %s aktualisieren und das Image neu bauen.", r.PkgName, r.PkgType, loc, r.InstalledVersion, fix),
		fmt.Sprintf("Update the package %s (%s)%s from %s to ≥ %s and rebuild the image.", r.PkgName, r.PkgType, loc, r.InstalledVersion, fix)), ""
}

// --- file name -----------------------------------------------------------------

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// ExportFilename names an export file after the image and the scan date,
// e.g. "con10er-0.7.1-scan-2026-12-19.md" for ghcr.io/callmetechie/con10er:0.7.1.
func ExportFilename(image string, at time.Time, ext string) string {
	ref := image
	if i := strings.Index(ref, "@"); i >= 0 {
		ref = ref[:i]
	}
	name, tag := ref, ""
	if i := strings.LastIndex(ref, ":"); i > strings.LastIndex(ref, "/") {
		name, tag = ref[:i], ref[i+1:]
	}
	if i := strings.LastIndex(name, "/"); i >= 0 {
		name = name[i+1:]
	}
	base := name
	if tag != "" {
		base += "-" + tag
	}
	base = strings.Trim(unsafeName.ReplaceAllString(base, "_"), "._-")
	if strings.HasPrefix(image, "sha256:") || base == "" {
		base = "image"
	}
	if len(base) > 80 {
		base = base[:80]
	}
	return fmt.Sprintf("%s-scan-%s.%s", base, at.UTC().Format("2006-01-02"), ext)
}

// --- Markdown ------------------------------------------------------------------

// mdCell makes text safe for a Markdown table cell.
func mdCell(s string) string {
	s = strings.NewReplacer("\r", " ", "\n", " ", "|", `\|`, "`", "'").Replace(strings.TrimSpace(s))
	if s == "" {
		return "–"
	}
	return s
}

// mdCode wraps s in backticks for a table cell (no backticks inside).
func mdCode(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return "–"
	}
	return "`" + strings.NewReplacer("`", "'", "|", `\|`, "\n", " ", "\r", " ").Replace(s) + "`"
}

// safeLink returns u if it is an http(s) URL without spaces or Markdown
// syntax, else "".
func safeLink(u string) string {
	u = strings.TrimSpace(u)
	if (!strings.HasPrefix(u, "https://") && !strings.HasPrefix(u, "http://")) || strings.ContainsAny(u, " \t\r\n<>()[]|`\"") {
		return ""
	}
	return u
}

// ExportMarkdown renders a scan for developers and AI assistants.
func ExportMarkdown(m ExportMeta, findings []Finding) []byte {
	en := m.en()
	t := func(de, e string) string {
		if en {
			return e
		}
		return de
	}
	var b bytes.Buffer
	w := func(format string, a ...any) { fmt.Fprintf(&b, format, a...) }

	w("# %s: %s\n\n", t("Schwachstellen-Scan", "Vulnerability scan"), strings.ReplaceAll(m.Image, "\n", " "))
	w("| %s | %s |\n|---|---|\n", t("Angabe", "Field"), t("Wert", "Value"))
	w("| Image | %s |\n", mdCode(m.Image))
	if m.ImageDigest != "" {
		w("| Digest | %s |\n", mdCode(m.ImageDigest))
	}
	if m.ImageID != "" {
		w("| %s | %s |\n", t("Image-ID", "Image ID"), mdCode(m.ImageID))
	}
	if m.Host != "" {
		w("| Host | %s |\n", mdCell(m.Host))
	}
	scanner := ScannerName(m.Scanner)
	if m.ScannerVersion != "" {
		scanner += " " + m.ScannerVersion
	}
	if m.ScannerImage != "" {
		scanner += " (" + mdCode(m.ScannerImage) + ")"
	}
	w("| Scanner | %s |\n", scanner)
	w("| %s | %s |\n", t("Schwachstellen-Datenbank", "Vulnerability database"), mdCell(m.DBVersion))
	w("| %s | %s |\n", t("Gescannt", "Scanned"), m.StartedAt.UTC().Format("2006-01-02 15:04 UTC"))
	if m.ScanID != "" {
		w("| %s | %s |\n", t("Scan-ID", "Scan ID"), mdCode(m.ScanID))
	}
	if m.Generator != "" {
		w("| %s | %s, %s |\n", t("Exportiert", "Exported"), mdCell(m.Generator), m.GeneratedAt.UTC().Format("2006-01-02 15:04 UTC"))
	}
	if m.Filter != "" {
		w("| %s | %s |\n", t("Auswahl", "Selection"), mdCell(m.Filter))
	} else {
		w("| %s | %s |\n", t("Auswahl", "Selection"), t("alle Befunde", "all findings"))
	}

	w("\n## %s\n\n", t("Zusammenfassung", "Summary"))
	w("| %s | %s | %s |\n|---|---:|---:|\n", t("Schweregrad", "Severity"), t("Befunde", "Findings"), t("behebbar", "fixable"))
	for _, s := range severitiesDesc {
		w("| %s | %d | %d |\n", SeverityLabel(s, m.Lang), m.Summary.BySeverity.get(s), m.Summary.FixableSeverity.get(s))
	}
	w("| **%s** | **%d** | **%d** |\n", t("Gesamt", "Total"), m.Summary.Total, m.Summary.Fixable)
	if m.Filter != "" {
		w("\n%s\n", t(fmt.Sprintf("Die Zusammenfassung zählt alle Befunde des Scans; dieser Export enthält %d davon (Auswahl siehe oben).", len(findings)),
			fmt.Sprintf("The summary counts every finding of the scan; this export contains %d of them (selection see above).", len(findings))))
	}

	if m.Assessment != "" {
		w("\n%s", m.Assessment)
	}

	if len(findings) == 0 {
		w("\n%s\n", t("Keine Befunde: Der Scanner hat für die Pakete dieses Images keine bekannten Schwachstellen gefunden.",
			"No findings: the scanner found no known vulnerabilities for the packages of this image."))
	} else {
		w("\n## %s\n\n", t("Was zu tun ist", "How to fix"))
		w("%s\n\n", t("Nach Paket, Version und Ort zusammengefasst, das Wichtigste zuerst. Ein Update behebt meist mehrere Befunde auf einmal.",
			"Grouped by package, version and location, most important first. One update usually fixes several findings at once."))
		for i, r := range Remediations(findings, m.Lang) {
			w("%d. **%s** %s", i+1, mdCell(r.PkgName), mdCode(r.InstalledVersion))
			if r.Location != "" {
				w(" %s %s", t("in", "in"), mdCode(r.Location))
			}
			w(" – %s: %s, %s", t("höchster Schweregrad", "highest severity"), SeverityLabel(r.Severity, m.Lang),
				t(fmt.Sprintf("%d Befund(e)", len(r.VulnIDs)), fmt.Sprintf("%d finding(s)", len(r.VulnIDs))))
			if r.FixedVersion != "" {
				w(", %s %s", t("behoben ab", "fixed in"), mdCode(r.FixedVersion))
			}
			w("\n   - %s\n", r.Hint)
			if r.Command != "" {
				w("   - %s: %s\n", t("Befehl", "Command"), mdCode(r.Command))
			}
			w("   - %s: %s\n", t("Betrifft", "Resolves"), strings.Join(r.VulnIDs, ", "))
		}

		w("\n## %s\n\n", t("Befunde", "Findings"))
		w("| %s | ID | %s | %s | %s | %s | %s | %s |\n|---|---|---|---|---|---|---|---|\n",
			t("Schweregrad", "Severity"), t("Paket", "Package"), t("Typ", "Type"), t("Installiert", "Installed"),
			t("Behoben in", "Fixed in"), t("Ort", "Location"), t("Titel", "Title"))
		for _, f := range findings {
			id := mdCell(f.VulnID)
			if u := safeLink(f.URL); u != "" {
				id = "[" + id + "](" + u + ")"
			}
			fixed := mdCode(f.FixedVersion)
			if f.FixedVersion == "" {
				fixed = t("keine Korrektur bekannt", "no fix known")
			}
			w("| %s | %s | %s | %s | %s | %s | %s | %s |\n", SeverityLabel(f.Severity, m.Lang), id, mdCode(f.PkgName), mdCell(f.PkgType),
				mdCode(f.InstalledVersion), fixed, mdCode(f.Location), mdCell(f.Title))
		}
	}

	w("\n## %s\n\n", t("Hinweise", "Notes"))
	w("- %s\n", t("Ein Scan vergleicht die Pakete im Image mit einer Datenbank bekannter Schwachstellen. Er findet nur bereits veröffentlichte Lücken "+
		"und prüft nicht, ob der betroffene Code zur Laufzeit erreichbar ist.",
		"A scan compares the packages in the image with a database of known vulnerabilities. It only finds published vulnerabilities "+
			"and does not check whether the affected code is reachable at runtime."))
	w("- %s\n", t("„Behoben in“ nennt die erste Version mit Korrektur. Mehrere Versionen (z. B. `1.26.12, 1.27.5`) stehen für mehrere Release-Linien: "+
		"die zur installierten Version passende genügt.",
		"\"Fixed in\" names the first version with a fix. Several versions (e.g. `1.26.12, 1.27.5`) stand for several release lines: "+
			"the one matching the installed version is enough."))
	w("- %s\n", t("Für KI-Assistenten: Schlage konkrete Änderungen an Dockerfile, go.mod, package.json oder requirements vor, die die Befunde oben beheben, "+
		"und nenne Befunde, die sich nicht durch ein Update beheben lassen. Erfinde keine Versionsnummern; nutze die Spalte „Behoben in“.",
		"For AI assistants: propose concrete changes to the Dockerfile, go.mod, package.json or requirements that fix the findings above, "+
			"and name findings an update cannot fix. Do not invent version numbers; use the \"Fixed in\" column."))
	return b.Bytes()
}

// --- CSV -----------------------------------------------------------------------

// csvSafe keeps spreadsheet programs from evaluating a cell as a formula.
func csvSafe(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

// ExportCSV renders one finding per row with a header row.
func ExportCSV(m ExportMeta, findings []Finding) []byte {
	var b bytes.Buffer
	cw := csv.NewWriter(&b)
	_ = cw.Write([]string{"severity", "vuln_id", "package", "type", "installed_version", "fixed_version", "fixable", "location", "title", "url",
		"scanner", "scanner_version", "db_version", "image", "image_digest", "scanned_at", "scan_id"})
	for _, f := range findings {
		_ = cw.Write([]string{string(f.Severity), csvSafe(f.VulnID), csvSafe(f.PkgName), csvSafe(f.PkgType), csvSafe(f.InstalledVersion),
			csvSafe(f.FixedVersion), strconv.FormatBool(f.Fixable()), csvSafe(f.Location), csvSafe(f.Title), csvSafe(f.URL),
			m.Scanner, csvSafe(m.ScannerVersion), csvSafe(m.DBVersion), csvSafe(m.Image), csvSafe(m.ImageDigest),
			m.StartedAt.UTC().Format(time.RFC3339), m.ScanID})
	}
	cw.Flush()
	return b.Bytes()
}

// --- SARIF 2.1.0 ---------------------------------------------------------------

type sarifMessage struct {
	Text     string `json:"text"`
	Markdown string `json:"markdown,omitempty"`
}

type sarifRule struct {
	ID                   string         `json:"id"`
	Name                 string         `json:"name,omitempty"`
	ShortDescription     sarifMessage   `json:"shortDescription"`
	FullDescription      *sarifMessage  `json:"fullDescription,omitempty"`
	HelpURI              string         `json:"helpUri,omitempty"`
	Help                 *sarifMessage  `json:"help,omitempty"`
	DefaultConfiguration map[string]any `json:"defaultConfiguration"`
	Properties           map[string]any `json:"properties"`
}

type sarifLocation struct {
	PhysicalLocation struct {
		ArtifactLocation struct {
			URI string `json:"uri"`
		} `json:"artifactLocation"`
	} `json:"physicalLocation"`
	Message *sarifMessage `json:"message,omitempty"`
}

type sarifResult struct {
	RuleID              string            `json:"ruleId"`
	RuleIndex           int               `json:"ruleIndex"`
	Level               string            `json:"level"`
	Message             sarifMessage      `json:"message"`
	Locations           []sarifLocation   `json:"locations"`
	PartialFingerprints map[string]string `json:"partialFingerprints"`
	Properties          map[string]any    `json:"properties"`
}

// sarifLevel maps severities to SARIF levels.
func sarifLevel(s Severity) string {
	switch s {
	case SeverityCritical, SeverityHigh:
		return "error"
	case SeverityMedium:
		return "warning"
	}
	return "note"
}

// securitySeverity is the score GitHub code scanning reads (CVSS-like:
// ≥ 9 critical, ≥ 7 high, ≥ 4 medium, > 0 low).
func securitySeverity(s Severity) string {
	switch s {
	case SeverityCritical:
		return "9.5"
	case SeverityHigh:
		return "8.0"
	case SeverityMedium:
		return "5.5"
	case SeverityLow:
		return "2.0"
	case SeverityNegligible:
		return "0.5"
	}
	return "0.0"
}

// ExportSARIF renders a SARIF 2.1.0 log with one rule per vulnerability ID
// and one result per finding. Findings without a known location point to
// the image's Dockerfile, where the fix (base image, dependencies) is made.
func ExportSARIF(m ExportMeta, findings []Finding) ([]byte, error) {
	en := m.en()
	t := func(de, e string) string {
		if en {
			return e
		}
		return de
	}
	rules := []sarifRule{}
	ruleIdx := map[string]int{}
	ruleSev := map[string]Severity{}
	results := []sarifResult{}
	for _, f := range findings {
		i, ok := ruleIdx[f.VulnID]
		if !ok {
			i = len(rules)
			ruleIdx[f.VulnID] = i
			desc := f.Title
			if desc == "" {
				desc = f.VulnID
			}
			r := sarifRule{ID: f.VulnID, Name: strings.Map(func(r rune) rune {
				if r == '-' || r == '.' || r == ':' {
					return '_'
				}
				return r
			}, f.VulnID), ShortDescription: sarifMessage{Text: firstLine(desc, 200)},
				HelpURI:              safeLink(f.URL),
				DefaultConfiguration: map[string]any{"level": sarifLevel(f.Severity)},
				Properties: map[string]any{"security-severity": securitySeverity(f.Severity),
					"tags": []string{"security", "vulnerability", string(f.Severity)}}}
			if f.Title != "" {
				r.FullDescription = &sarifMessage{Text: f.Title}
			}
			rules = append(rules, r)
			ruleSev[f.VulnID] = f.Severity
		} else if f.Severity.Rank() > ruleSev[f.VulnID].Rank() {
			ruleSev[f.VulnID] = f.Severity
			rules[i].DefaultConfiguration["level"] = sarifLevel(f.Severity)
			rules[i].Properties["security-severity"] = securitySeverity(f.Severity)
			rules[i].Properties["tags"] = []string{"security", "vulnerability", string(f.Severity)}
		}
		fixed := f.FixedVersion
		if fixed == "" {
			fixed = t("keine Korrektur bekannt", "no fix known")
		}
		msg := t(fmt.Sprintf("%s: Paket %s %s (%s) ist betroffen; behoben in: %s. Image: %s", f.VulnID, f.PkgName, f.InstalledVersion, f.PkgType, fixed, m.Image),
			fmt.Sprintf("%s: package %s %s (%s) is affected; fixed in: %s. Image: %s", f.VulnID, f.PkgName, f.InstalledVersion, f.PkgType, fixed, m.Image))
		var locs []sarifLocation
		for p := range strings.SplitSeq(f.Location, ",") {
			p = strings.TrimPrefix(strings.TrimSpace(p), "/")
			if p == "" {
				continue
			}
			var l sarifLocation
			l.PhysicalLocation.ArtifactLocation.URI = p
			locs = append(locs, l)
		}
		if len(locs) == 0 {
			var l sarifLocation
			l.PhysicalLocation.ArtifactLocation.URI = "Dockerfile"
			l.Message = &sarifMessage{Text: m.Image}
			locs = append(locs, l)
		}
		sum := sha256.Sum256([]byte(strings.Join([]string{m.Image, f.VulnID, f.PkgName, f.InstalledVersion, f.Location}, "\x00")))
		results = append(results, sarifResult{RuleID: f.VulnID, RuleIndex: i, Level: sarifLevel(f.Severity), Message: sarifMessage{Text: msg},
			Locations: locs, PartialFingerprints: map[string]string{"con10erFinding/v1": hex.EncodeToString(sum[:16])},
			Properties: map[string]any{"package": f.PkgName, "packageType": f.PkgType, "installedVersion": f.InstalledVersion,
				"fixedVersion": f.FixedVersion, "severity": string(f.Severity), "image": m.Image}})
	}
	driver := map[string]any{"name": ScannerName(m.Scanner), "rules": rules}
	switch m.Scanner {
	case Grype:
		driver["informationUri"] = "https://github.com/anchore/grype"
	case Trivy:
		driver["informationUri"] = "https://github.com/aquasecurity/trivy"
	}
	if m.ScannerVersion != "" {
		driver["version"] = m.ScannerVersion
		driver["semanticVersion"] = strings.TrimPrefix(m.ScannerVersion, "v")
	}
	run := map[string]any{
		"tool":    map[string]any{"driver": driver},
		"results": results,
		"automationDetails": map[string]any{
			"id": "con10er/" + m.Scanner + "/" + strings.Trim(unsafeName.ReplaceAllString(m.Image, "_"), "_") + "/",
		},
		"properties": map[string]any{"image": m.Image, "imageDigest": m.ImageDigest, "dbVersion": m.DBVersion,
			"scanId": m.ScanID, "scannedAt": m.StartedAt.UTC().Format(time.RFC3339), "generator": m.Generator},
	}
	log := map[string]any{
		"$schema": "https://json.schemastore.org/sarif-2.1.0.json",
		"version": "2.1.0",
		"runs":    []any{run},
	}
	return json.MarshalIndent(log, "", "  ")
}
