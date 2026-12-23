package scanassess

import (
	"fmt"
	"strings"
	"time"
)

var headlines = map[string]map[Headline]string{
	"de": {HeadNone: "Nichts zu tun", HeadUpdate: "Bald aktualisieren", HeadCheck: "Bald prüfen", HeadFix: "Bald beheben", HeadNow: "Jetzt handeln", HeadOld: "Neuerer Scan vorhanden"},
	"en": {HeadNone: "Nothing to do", HeadUpdate: "Update soon", HeadCheck: "Check soon", HeadFix: "Fix soon", HeadNow: "Act now", HeadOld: "Newer scan available"},
}

// Excluded says that n findings do not count because of exceptions, the first
// of which ends at until.
func Excluded(n int, until time.Time, lang string) string {
	switch {
	case n <= 0:
		return ""
	case lang == "en":
		return num(n, "1 finding is", "%d findings are") + " excluded by an exception, valid until " + until.Format(time.DateOnly) + "."
	}
	return num(n, "1 Fund ist", "%d Funde sind") + " durch eine Ausnahme ausgeklammert, gültig bis " + until.Format("02.01.2006") + "."
}

// Markdown is the section of an export; answered is when a model answered
// (nil: the rules did), notice an additional line (Excluded).
func Markdown(a Assessment, head Headline, notice string, answered *time.Time, lang string) string {
	t := func(de, en string) string {
		if lang == "en" {
			return en
		}
		return de
	}
	if lang != "en" {
		lang = "de"
	}
	esc := strings.NewReplacer("|", `\|`, "*", `\*`, "_", `\_`, "<", "&lt;", "[", `\[`, "\n", " ", "\r", " ").Replace
	var b strings.Builder
	fmt.Fprintf(&b, "## %s\n\n**%s**\n\n", t("Einordnung", "Assessment"), headlines[lang][head])
	why := a.Why
	if a.Uncertainty != "" {
		why = append(append([]string{}, why...), a.Uncertainty)
	}
	fmt.Fprintf(&b, "%s\n", esc(strings.Join(why, " ")))
	if notice != "" {
		fmt.Fprintf(&b, "\n%s\n", esc(notice))
	}
	if len(a.Steps) > 0 {
		fmt.Fprintf(&b, "\n%s\n\n", t("Empfehlung:", "Recommendation:"))
		for i, s := range a.Steps {
			fmt.Fprintf(&b, "%d. %s\n", i+1, esc(s))
		}
	}
	note := t("Nach festen Regeln von CON10ER.", "By fixed rules of CON10ER.")
	if answered != nil {
		note = fmt.Sprintf(t("Einschätzung der KI vom %s. Sie kann sich irren.", "Assessment by the AI from %s. It can be wrong."), answered.UTC().Format("2006-01-02 15:04 UTC"))
	}
	fmt.Fprintf(&b, "\n_%s_\n", note)
	return b.String()
}
