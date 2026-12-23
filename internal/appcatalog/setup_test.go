package appcatalog

import (
	"strings"
	"testing"
)

// Every app of the catalog has a decision, and none that shows a password
// of its own at the installation is listed as waiting for its owner.
func TestSetupCoversCatalog(t *testing.T) {
	c := officialCatalog(t)
	for _, tpl := range c.Apps {
		id := tpl.ID
		_, waits := setupApps[id]
		why, none := setupNone[id]
		if waits == none || none && why == "" {
			t.Errorf("%s: in both lists or in none", id)
		}
		if waits && len(tpl.Domain.Routes) == 0 {
			t.Errorf("%s waits for its owner without a web address", id)
		}
		for _, p := range tpl.Parameters {
			if waits && p.ShowOnce && id != "wg-easy" {
				t.Errorf("%s: %s sets a password at the installation", id, p.Name)
			}
		}
		// A default login is the one the description or a note above the form names.
		text := tpl.Details.DE
		for _, n := range tpl.Notes {
			text += "\n" + n.Text.DE
		}
		if s := setupApps[id]; s.User != "" && (!strings.Contains(text, s.User) ||
			!strings.Contains(text, "„"+s.Password+"“") && !strings.Contains(text, "Passwort "+s.Password+".")) {
			t.Errorf("%s: default login is not the one of the description", id)
		}
	}
	if n := len(setupApps) + len(setupNone); n != len(c.Apps) {
		t.Errorf("%d decisions for %d apps", n, len(c.Apps))
	}
	// Reproducible without the lists: the description says who becomes the
	// administrator.
	for _, tpl := range c.Apps {
		id, d := tpl.ID, tpl.Details.DE
		if _, ok := setupApps[id]; !ok && (strings.Contains(d, "erste Konto") || strings.Contains(d, "Erste Anmeldung") && strings.Contains(d, "@")) {
			t.Errorf("%s: %s", id, d)
		}
	}
	if _, ok := SetupNeeded("wg-easy", map[string]string{"WG_HOST": "vpn.example.net", "WG_PORT": "51820"}); ok {
		t.Error("wg-easy with its login set waits for nobody")
	}
	if _, ok := SetupNeeded("wg-easy", nil); !ok {
		t.Error("wg-easy without WG_HOST shows its wizard")
	}
}
