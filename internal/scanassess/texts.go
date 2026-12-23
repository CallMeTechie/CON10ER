package scanassess

import (
	"fmt"
	"strings"
)

// textSet holds the sentences of the rules in one language.
type textSet struct {
	critical, high, both func(c, h int) string
	fixable              func(fix, of int) string
	noFix                string
	// scan starts the first sentence; scanRest replaces it when exceptions
	// exclude findings.
	scan, scanRest string
	minor          func(n int) string
	minorFix       func(n int) string
	usage          map[Usage]string
	exposure       map[Exposure]string
	why            map[string]string
	steps          map[string][]string
}

func num(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return fmt.Sprintf(many, n)
}

var german = textSet{
	scan: "Der Scan hat ", scanRest: "Ohne die ausgeklammerten Funde hat der Scan ",
	critical: func(c, _ int) string {
		return num(c, "Der Scan hat 1 kritische Schwachstelle gefunden.", "Der Scan hat %d kritische Schwachstellen gefunden.")
	},
	high: func(_, h int) string {
		return num(h, "Der Scan hat 1 Schwachstelle der Stufe „hoch“ gefunden, aber keine kritische.",
			"Der Scan hat %d Schwachstellen der Stufe „hoch“ gefunden, aber keine kritische.")
	},
	both: func(c, h int) string {
		return fmt.Sprintf("Der Scan hat %d kritische und %d hohe Schwachstellen gefunden.", c, h)
	},
	fixable: func(fix, of int) string {
		if fix == of {
			if fix == 1 {
				return "Dafür gibt es schon eine Korrektur."
			}
			return "Für alle gibt es schon eine Korrektur."
		}
		return fmt.Sprintf("Für %d davon gibt es schon eine Korrektur.", fix)
	},
	noFix: "Dafür gibt es noch keine Korrektur, du kannst sie also heute nicht durch ein Update schließen.",
	minor: func(n int) string {
		return num(n, "Der Scan hat nur 1 Fund der Stufe „mittel“ oder niedriger.", "Der Scan hat nur Funde der Stufe „mittel“ oder niedriger (%d).")
	},
	minorFix: func(n int) string {
		return num(n, "1 davon lässt sich beheben; das kommt mit dem nächsten normalen Update.",
			"%d davon lassen sich beheben; das kommt mit dem nächsten normalen Update.")
	},
	usage: map[Usage]string{
		Running:      "Ein Container mit diesem Image läuft",
		Stopped:      "Der Container mit diesem Image läuft gerade nicht.",
		Unused:       "Kein Container auf diesem Host nutzt das Image.",
		UsageUnknown: "Ob ein Container dieses Image nutzt, ist gerade nicht bekannt. Sicherheitshalber gilt es hier als benutzt.",
	},
	exposure: map[Exposure]string{
		Public:          " und ist von außen erreichbar.",
		Internal:        ". Soweit CON10ER sieht, ist er nicht von außen erreichbar.",
		ExposureUnknown: ". Ob er von außen erreichbar ist, ist nicht bekannt.",
	},
	why: map[string]string{
		"critical_fixable": "Solche Lücken werden oft schnell angegriffen, deshalb sollte das Update nicht warten.",
		"high_fixable":     "Das ist kein Notfall, sollte aber in den nächsten Tagen erledigt werden.",
		"newer_image":      "Es gibt inzwischen einen neueren Stand dieses Images. Ob er die Funde behebt, zeigt erst ein neuer Scan.",
		"critical_open":    "Weil kritische Lücken offen bleiben, lohnt es sich, den Zugang einzuschränken, bis es eine Korrektur gibt.",
		"changed":          "Der laufende Container nutzt inzwischen einen anderen Stand des Images als den geprüften. Das Ergebnis passt deshalb vielleicht nicht mehr.",
		"stopped_critical": "Solange er steht, kann niemand die Lücken nutzen. Vor dem nächsten Start brauchst du ein Update.",
		"other_state":      "Der Container nutzt inzwischen einen anderen Stand dieses Images als den geprüften.",
		RuleOld:            "Es gibt einen neueren Scan dieses Images. Was heute gilt, steht dort.",
		"clean":            "Der Scan hat keine bekannten Schwachstellen gefunden.",
		"unused":           "Ein Image, das nur auf der Platte liegt, kann niemand angreifen.",
		"stopped":          "Solange er steht, kann niemand die Funde nutzen.",
		"no_fix":           "Das heißt nicht, dass die Funde harmlos sind. Es gibt nur heute nichts, was du einspielen kannst.",
		"minor":            "Dafür musst du nicht extra tätig werden.",
		"module_critical":  "Mindestens eine wichtige Einstellung öffnet Angreifern den Weg. Das lässt sich ändern und sollte nicht warten.",
		"module_high":      "Diese Einstellungen lassen sich ändern. Das ist kein Notfall, sollte aber in den nächsten Tagen passieren.",
		"module_clean":     "Die Prüfung hat nichts gefunden, was offen ist. Sie zeigt aber nur den Stand von diesem Zeitpunkt.",
		"module_minor":     "Offen sind nur Punkte der Stufe „mittel“ oder niedriger. Sie machen das System etwas sicherer, sind aber nicht dringend.",
		"stale_scan":       "Der Scan ist %d Tage alt. Seitdem können neue Schwachstellen bekannt geworden sein.",
		"stale_db":         "Die Datenbank des Scanners war beim Scan schon %d Tage alt. Neuere Schwachstellen kannte sie nicht.",
		"module_stale":     "Die Prüfung ist %d Tage alt. Seitdem kann sich einiges geändert haben.",
		"module_count":     "Offene Punkte der Prüfung: %d kritische und %d hohe.",
	},
	steps: map[string][]string{
		"critical_fixable": {"Aktualisiere das Image heute auf eine Version mit der Korrektur.", "Starte den Container damit neu und prüfe kurz, ob alles läuft.", "Scanne das neue Image noch einmal."},
		"high_fixable":     {"Aktualisiere das Image in den nächsten Tagen auf eine Version mit der Korrektur.", "Scanne das neue Image noch einmal."},
		"newer_image":      {"Lade den neueren Stand des Images und starte den Container damit neu.", "Scanne das Image danach noch einmal."},
		"critical_open":    {"Prüfe, ob die Anwendung wirklich von außen erreichbar sein muss, oder schütze sie mit einer Anmeldung.", "Sieh beim Hersteller des Images nach einer neueren Version.", "Scanne in ein paar Tagen noch einmal."},
		"changed":          {"Scanne das Image noch einmal, damit das Ergebnis zum laufenden Container passt."},
		"stale":            {"Scanne das Image noch einmal.", "Lege einen Zeitplan an, damit das künftig von allein passiert."},
		"stopped_critical": {"Aktualisiere das Image, bevor du den Container wieder startest.", "Brauchst du ihn nicht mehr, lösche Container und Image."},
		RuleOld:            {"Öffne den neuesten Scan dieses Images."},
		"clean":            {"Lass das Image regelmäßig scannen, damit du neue Funde bemerkst."},
		"unused":           {"Brauchst du das Image nicht mehr, lösche es.", "Willst du es wieder nutzen, lade vorher den neuesten Stand."},
		"stopped":          {"Lade vor dem nächsten Start den neuesten Stand des Images."},
		"no_fix":           {"Lass das Image regelmäßig scannen, dann siehst du, sobald es eine Korrektur gibt.", "Sieh ab und zu nach, ob der Hersteller eine neuere Version des Images anbietet."},
		"minor":            {"Halte das Image mit normalen Updates aktuell."},
		"module_critical":  {"Öffne unten die kritischen Punkte und ändere die Einstellung wie beschrieben.", "Starte die Prüfung danach noch einmal."},
		"module_high":      {"Geh unten die Punkte der Stufe „hoch“ durch und ändere die Einstellungen wie beschrieben.", "Starte die Prüfung danach noch einmal."},
		"module_stale":     {"Starte die Prüfung noch einmal."},
		"module_clean":     {"Wiederhole die Prüfung nach größeren Änderungen."},
		"module_minor":     {"Erledige die Punkte unten, wenn du ohnehin etwas an den Einstellungen änderst."},
	},
}

var english = textSet{
	scan: "The scan found ", scanRest: "Without the excluded findings, the scan found ",
	critical: func(c, _ int) string {
		return num(c, "The scan found 1 critical vulnerability.", "The scan found %d critical vulnerabilities.")
	},
	high: func(_, h int) string {
		return num(h, "The scan found 1 vulnerability rated “high”, but no critical one.",
			"The scan found %d vulnerabilities rated “high”, but no critical one.")
	},
	both: func(c, h int) string {
		return fmt.Sprintf("The scan found %d critical and %d high vulnerabilities.", c, h)
	},
	fixable: func(fix, of int) string {
		if fix == of {
			if fix == 1 {
				return "A fix is already available."
			}
			return "Fixes for all of them are already available."
		}
		return fmt.Sprintf("Fixes for %d of them are already available.", fix)
	},
	noFix: "There is no fix yet, so you cannot close them with an update today.",
	minor: func(n int) string {
		return num(n, "The scan found only 1 finding rated “medium” or lower.", "The scan found only findings rated “medium” or lower (%d).")
	},
	minorFix: func(n int) string {
		return num(n, "1 of them can be fixed; that comes with the next normal update.",
			"%d of them can be fixed; that comes with the next normal update.")
	},
	usage: map[Usage]string{
		Running:      "A container with this image is running",
		Stopped:      "The container with this image is not running right now.",
		Unused:       "No container on this host uses the image.",
		UsageUnknown: "It is not known right now whether a container uses this image. To be safe, it counts as used here.",
	},
	exposure: map[Exposure]string{
		Public:          " and can be reached from outside.",
		Internal:        ". As far as CON10ER can see, it cannot be reached from outside.",
		ExposureUnknown: ". It is not known whether it can be reached from outside.",
	},
	why: map[string]string{
		"critical_fixable": "Such holes are often attacked quickly, so the update should not wait.",
		"high_fixable":     "This is not an emergency, but it should be done in the next few days.",
		"newer_image":      "There is a newer state of this image by now. Only a new scan shows whether it fixes the findings.",
		"critical_open":    "Because critical holes stay open, it is worth limiting access until there is a fix.",
		"changed":          "The running container now uses another state of the image than the one scanned. The result may no longer fit.",
		"stopped_critical": "While it is stopped, nobody can use the holes. You need an update before the next start.",
		"other_state":      "The container now uses another state of this image than the one scanned.",
		RuleOld:            "There is a newer scan of this image. What counts today is written there.",
		"clean":            "The scan found no known vulnerabilities.",
		"unused":           "Nobody can attack an image that only sits on the disk.",
		"stopped":          "While it is stopped, nobody can use the findings.",
		"no_fix":           "That does not mean the findings are harmless. There is just nothing you can install today.",
		"minor":            "You do not need to do anything special about them.",
		"module_critical":  "At least one important setting opens the way for attackers. It can be changed and should not wait.",
		"module_high":      "These settings can be changed. This is not an emergency, but it should happen in the next few days.",
		"module_clean":     "The check found nothing that is open. It only shows the state at that time, though.",
		"module_minor":     "Only items rated “medium” or lower are open. They make the system a little safer but are not urgent.",
		"stale_scan":       "The scan is %d days old. New vulnerabilities may have become known since then.",
		"stale_db":         "The scanner's database was already %d days old when the scan ran. It did not know newer vulnerabilities.",
		"module_stale":     "The check is %d days old. A lot may have changed since then.",
		"module_count":     "Open items of the check: %d critical and %d high.",
	},
	steps: map[string][]string{
		"critical_fixable": {"Update the image today to a version with the fix.", "Restart the container with it and briefly check that everything works.", "Scan the new image again."},
		"high_fixable":     {"Update the image in the next few days to a version with the fix.", "Scan the new image again."},
		"newer_image":      {"Pull the newer state of the image and restart the container with it.", "Scan the image again afterwards."},
		"critical_open":    {"Check whether the application really has to be reachable from outside, or protect it with a sign-in.", "Look for a newer version from the maker of the image.", "Scan again in a few days."},
		"changed":          {"Scan the image again so that the result fits the running container."},
		"stale":            {"Scan the image again.", "Create a schedule so that this happens by itself in future."},
		"stopped_critical": {"Update the image before you start the container again.", "If you no longer need it, delete the container and the image."},
		RuleOld:            {"Open the newest scan of this image."},
		"clean":            {"Have the image scanned regularly so that you notice new findings."},
		"unused":           {"If you no longer need the image, delete it.", "If you want to use it again, pull the newest state first."},
		"stopped":          {"Pull the newest state of the image before the next start."},
		"no_fix":           {"Have the image scanned regularly; you then see as soon as there is a fix.", "Check from time to time whether the maker offers a newer version of the image."},
		"minor":            {"Keep the image up to date with normal updates."},
		"module_critical":  {"Open the critical items below and change the setting as described.", "Run the check again afterwards."},
		"module_high":      {"Go through the items rated “high” below and change the settings as described.", "Run the check again afterwards."},
		"module_stale":     {"Run the check again."},
		"module_clean":     {"Repeat the check after larger changes."},
		"module_minor":     {"Do the items below when you change the settings anyway."},
	},
}

func texts(id string, f Facts, lang string) (why, steps []string) {
	t := german
	if lang == "en" {
		t = english
	}
	steps = append([]string{}, t.steps[id]...)
	if f.Scope != Image {
		if n := f.Found.Critical + f.Found.High; n > 0 {
			why = append(why, fmt.Sprintf(t.why["module_count"], f.Found.Critical, f.Found.High))
		}
		if id != "module_stale" {
			why = append(why, t.why[id])
		}
		if f.staleScan() {
			why = append(why, fmt.Sprintf(t.why["module_stale"], f.ScanAgeDays))
		}
		return why, steps
	}

	big, fix := f.Found.Critical+f.Found.High, f.Fixable.Critical+f.Fixable.High
	first := ""
	switch {
	case f.Found.Total() == 0:
		first = t.why["clean"]
	case f.Found.Critical > 0 && f.Found.High > 0:
		first = t.both(f.Found.Critical, f.Found.High)
	case f.Found.Critical > 0:
		first = t.critical(f.Found.Critical, 0)
	case f.Found.High > 0:
		first = t.high(0, f.Found.High)
	default:
		first = t.minor(f.Found.Total())
	}
	switch {
	case big > 0 && fix > 0:
		first += " " + t.fixable(fix, big)
	case big > 0:
		first += " " + t.noFix
	case f.Fixable.Total() > 0:
		first += " " + t.minorFix(f.Fixable.Total())
	}
	if f.Excepted > 0 {
		first = strings.Replace(first, t.scan, t.scanRest, 1)
	}
	why = append(why, first)

	where := t.usage[f.Usage]
	if f.Usage == Running {
		where += t.exposure[f.Exposure]
	}
	if id == RuleOld && f.Changed {
		where = t.why["other_state"]
	}
	why = append(why, where)
	if id != "clean" && id != "stale" {
		why = append(why, t.why[id])
	}
	switch {
	case f.NewerScan:
	case f.staleScan():
		why = append(why, fmt.Sprintf(t.why["stale_scan"], f.ScanAgeDays))
	case f.staleDB():
		why = append(why, fmt.Sprintf(t.why["stale_db"], f.DBAgeDays))
	}
	for i := range why {
		why[i] = strings.TrimSpace(why[i])
	}
	return why, steps
}
