package appcatalog

// Apps that wait for their owner. After the first start they show everybody
// who opens them how to create the administrator, or they let everybody in
// with a password that is written in their documentation: whoever finds the
// address first owns the app. CON10ER keeps such an address behind its own
// sign-in until the owner says that the account is there.
//
// The format of the templates has no field for this (see cloud.go), so the
// apps are listed here. TestSetupCoversCatalog fails when an app of the
// catalog is in neither list: a new template needs a decision.

// Setup is what the owner of an app has to do first.
type Setup struct {
	// User and Password are the public default login that has to be changed;
	// empty when the app asks for a new account.
	User, Password string
}

// setupApps show their first setup to everybody.
var setupApps = map[string]Setup{
	"adguard-home":   {}, // wizard, creates the login
	"audiobookshelf": {}, // creates the root user
	"bookstack":      {User: "admin@admin.com", Password: "password"},
	"displix":        {User: "admin@displix.local", Password: "displix"},
	"forgejo":        {}, // installation page, the first account administers
	"ghost":          {}, // /ghost creates the owner
	"gitea":          {}, // installation page, the first account administers
	"home-assistant": {}, // onboarding creates the owner
	"immich":         {}, // the first account administers
	"jellyfin":       {}, // wizard, creates the administrator
	"joplin":         {User: "admin@localhost", Password: "admin"},
	"mattermost":     {}, // the first account administers
	"mealie":         {User: "changeme@example.com", Password: "MyPassword"},
	"n8n":            {}, // creates the owner
	"navidrome":      {}, // the first account administers
	"uptime-kuma":    {}, // creates the administrator
	"wg-easy":        {}, // only without WG_HOST and WG_PORT, see SetupNeeded
	"wordpress":      {}, // installation page
}

// setupNone are the apps nobody can take over through their address, with
// the reason.
var setupNone = map[string]string{
	"authentik":       "password of the administrator is set at the installation",
	"dev-box":         "no web interface; a terminal and SSH with a key",
	"docker-registry": "user and password are set at the installation",
	"dozzle":          "no accounts; the template recommends the route login",
	"freshrss":        "user and password are set at the installation",
	"grafana":         "password of the administrator is set at the installation",
	"homepage":        "no accounts; the template recommends the route login",
	"loki":            "no accounts; the template recommends the route login",
	"mariadb":         "no web interface, passwords are set at the installation",
	"matrix-synapse":  "registration is off, accounts are created in the container",
	"mosquitto":       "no web interface, password is set at the installation",
	"nextcloud":       "password of the administrator is set at the installation",
	"node-red":        "no accounts; the template recommends the route login",
	"paperless-ngx":   "password of the administrator is set at the installation",
	"pihole":          "password is set at the installation",
	"postgresql":      "no web interface, password is set at the installation",
	"prometheus":      "no accounts; the template recommends the route login",
	"redis":           "no web interface, password is set at the installation",
	"rocketchat":      "password of the administrator is set at the installation",
	"stirling-pdf":    "no accounts; the template recommends the route login",
	"vaultwarden":     "the first account has no special rights, /admin needs the token of the installation",
	"vikunja":         "no administrator: the first account has no special rights",
	"woodpecker":      "sign-in through the Git platform, the administrator is set at the installation",
	"zigbee2mqtt":     "no accounts; the template recommends the route login",
}

// SetupNeeded reports whether an app installed with these values waits for
// its owner. It goes by the ID, so it also holds for a copy of the template
// in another catalog.
func SetupNeeded(appID string, values map[string]string) (Setup, bool) {
	s, ok := setupApps[appID]
	if appID == "wg-easy" && values["WG_HOST"] != "" && values["WG_PORT"] != "" {
		return Setup{}, false // the installation sets user and password
	}
	return s, ok
}
