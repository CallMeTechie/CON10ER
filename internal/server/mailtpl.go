package server

import (
	"bytes"
	"html/template"
	"strings"
	"time"

	"github.com/callmetechie/con10er/internal/notify"
)

// System mail (0.4.2): messages CON10ER sends to one person, in the
// person's language (German unless they chose English), as plain text and
// HTML.

// mailContent is one rendered system mail before it is laid out.
type mailContent struct {
	Subject   string
	Heading   string
	Paras     []string
	Facts     [][2]string // label, value
	Button    string
	Link      string
	Note      string // small print under the button
	Event     string
	Lang      string
	Footer    string
	Signature string
	// Quote is a message shown in a grey box after the paragraphs (support requests).
	Quote string
	// Brand replaces the CON10ER head with the name of the provider or
	// operator the mail comes from (support requests, 0.6.0).
	Brand string
	// FooterText replaces the standard footer.
	FooterText string
}

// brandInitials returns up to two initials of a name ("NetHost GmbH" → "NG").
func brandInitials(name string) string {
	var out []rune
	for _, w := range strings.Fields(name) {
		r := []rune(w)
		if len(r) > 0 && len(out) < 2 {
			out = append(out, []rune(strings.ToUpper(string(r[0])))...)
		}
	}
	return string(out)
}

// mailLang returns "en" for users who chose English, "de" otherwise.
func mailLang(locale string) string {
	if locale == "en" {
		return "en"
	}
	return "de"
}

// tr picks the German or English text.
func tr(lang, de, en string) string {
	if lang == "en" {
		return en
	}
	return de
}

// mailTime formats t in the user's time zone (UTC when none is set).
func mailTime(t time.Time, lang, tz string) string {
	loc := time.UTC
	if tz != "" {
		if l, err := time.LoadLocation(tz); err == nil {
			loc = l
		}
	}
	t = t.In(loc)
	if lang == "en" {
		return t.Format("2 Jan 2006, 15:04 MST")
	}
	return t.Format("02.01.2006, 15:04 MST")
}

var mailHTML = template.Must(template.New("mail").Parse(`<!DOCTYPE html>
<html lang="{{.Lang}}"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>{{.Subject}}</title></head>
<body style="margin:0;padding:0;background:#f3f5f9;font-family:Inter,Segoe UI,Helvetica,Arial,sans-serif;color:#1b2333">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="background:#f3f5f9;padding:32px 12px"><tr><td align="center">
<table role="presentation" width="560" cellpadding="0" cellspacing="0" style="max-width:560px;width:100%;background:#ffffff;border:1px solid #e1e6ef;border-radius:12px">
{{if .Brand}}<tr><td style="padding:20px 32px;border-bottom:1px solid #e1e6ef;font-family:Montserrat,Segoe UI,Helvetica,Arial,sans-serif;font-weight:700;font-size:16px;color:#0b1f4d"><span style="display:inline-block;width:26px;height:26px;line-height:26px;text-align:center;border-radius:6px;background:#9333ea;color:#ffffff;font-size:11px;margin-right:8px;vertical-align:middle">{{.BrandInitials}}</span><span style="vertical-align:middle">{{.Brand}}</span></td></tr>{{else}}<tr><td style="padding:22px 32px;border-bottom:1px solid #e1e6ef;font-family:Montserrat,Segoe UI,Helvetica,Arial,sans-serif;font-weight:700;font-size:18px;letter-spacing:.5px;color:#0b1f4d">CON<span style="color:#1f4b99">10</span>ER</td></tr>{{end}}
<tr><td style="padding:28px 32px 8px">
<h1 style="margin:0 0 16px;font-family:Montserrat,Segoe UI,Helvetica,Arial,sans-serif;font-size:20px;line-height:1.3;color:#0b1f4d">{{.Heading}}</h1>
{{range .Paras}}<p style="margin:0 0 14px;font-size:14px;line-height:1.6">{{.}}</p>{{end}}
{{if .Quote}}<div style="margin:0 0 18px;padding:12px 14px;background:#f3f5f9;border:1px solid #e1e6ef;border-radius:8px;font-size:13px;line-height:1.6;white-space:pre-wrap">{{.Quote}}</div>{{end}}
{{if .Facts}}<table role="presentation" cellpadding="0" cellspacing="0" style="margin:4px 0 18px;font-size:13px;line-height:1.6">{{range .Facts}}<tr><td style="padding:2px 16px 2px 0;color:#5b6577;white-space:nowrap">{{index . 0}}</td><td style="padding:2px 0">{{index . 1}}</td></tr>{{end}}</table>{{end}}
{{if .Link}}<p style="margin:8px 0 18px"><a href="{{.Link}}" style="display:inline-block;background:#1f4b99;color:#ffffff;text-decoration:none;font-weight:600;font-size:14px;padding:11px 20px;border-radius:8px">{{.Button}}</a></p>
<p style="margin:0 0 14px;font-size:12px;line-height:1.5;color:#5b6577;word-break:break-all">{{.Link}}</p>{{end}}
{{if .Note}}<p style="margin:0 0 14px;font-size:12px;line-height:1.5;color:#5b6577">{{.Note}}</p>{{end}}
</td></tr>
<tr><td style="padding:16px 32px 22px;border-top:1px solid #e1e6ef;font-size:12px;line-height:1.5;color:#5b6577">{{.Footer}}</td></tr>
</table></td></tr></table></body></html>
`))

// render turns c into a system mail for to.
func (c mailContent) render(to string) notify.Mail {
	c.Footer = tr(c.Lang, "Diese Nachricht hat CON10ER automatisch gesendet. Antworten erreichen niemanden.",
		"This message was sent automatically by CON10ER. Replies do not reach anyone.")
	if c.FooterText != "" {
		c.Footer = c.FooterText
	}
	var t strings.Builder
	if c.Brand != "" {
		t.WriteString(c.Brand + "\n\n")
	}
	t.WriteString(c.Heading + "\n\n")
	for _, p := range c.Paras {
		t.WriteString(p + "\n\n")
	}
	if c.Quote != "" {
		t.WriteString("> " + strings.ReplaceAll(c.Quote, "\n", "\n> ") + "\n\n")
	}
	for _, f := range c.Facts {
		t.WriteString(f[0] + ": " + f[1] + "\n")
	}
	if len(c.Facts) > 0 {
		t.WriteString("\n")
	}
	if c.Link != "" {
		t.WriteString(c.Button + ":\n" + c.Link + "\n\n")
	}
	if c.Note != "" {
		t.WriteString(c.Note + "\n\n")
	}
	t.WriteString("-- \n" + c.Footer + "\n")
	var h bytes.Buffer
	view := struct {
		mailContent
		BrandInitials string
	}{c, brandInitials(c.Brand)}
	if err := mailHTML.Execute(&h, view); err != nil {
		h.Reset()
	}
	return notify.Mail{To: to, Subject: c.Subject, Text: t.String(), HTML: h.String(), Event: c.Event}
}

// verifyMail asks to confirm an address.
func verifyMail(lang, name, email, link string, changed bool) mailContent {
	c := mailContent{Lang: lang, Event: "user.email.verify", Link: link,
		Subject: tr(lang, "Bestätige deine E-Mail-Adresse", "Confirm your e-mail address"),
		Heading: tr(lang, "E-Mail-Adresse bestätigen", "Confirm your e-mail address"),
		Button:  tr(lang, "Adresse bestätigen", "Confirm address"),
		Note: tr(lang, "Der Link gilt 24 Stunden und nur einmal. Wenn du das nicht warst, ignoriere diese Nachricht: ohne Bestätigung ändert sich nichts.",
			"The link is valid for 24 hours and works once. If this was not you, ignore this message: nothing changes without confirmation."),
	}
	if changed {
		c.Paras = []string{
			tr(lang, "Hallo "+name+",", "Hello "+name+","),
			tr(lang, "für dein CON10ER-Konto wurde die neue Adresse "+email+" angegeben. Bestätige sie, damit sie gilt; bis dahin bleibt deine bisherige Adresse gültig.",
				"The new address "+email+" was entered for your CON10ER account. Confirm it to put it in force; until then your previous address stays valid."),
		}
	} else {
		c.Paras = []string{
			tr(lang, "Hallo "+name+",", "Hello "+name+","),
			tr(lang, "bitte bestätige, dass "+email+" deine Adresse für CON10ER ist. Danach kannst du dein Passwort per E-Mail zurücksetzen und Benachrichtigungen erhalten.",
				"Please confirm that "+email+" is your address for CON10ER. Afterwards you can reset your password by e-mail and receive notifications."),
		}
	}
	return c
}

// emailChangeNotice tells the old address about a requested change. With
// revert, the button "Das war ich nicht" drops the change.
func emailChangeNotice(lang, name, newEmail, revert string) mailContent {
	return mailContent{Lang: lang, Event: "user.email.change", Link: revert,
		Button: tr(lang, "Das war ich nicht", "This was not me"),
		Note: tr(lang, "Der Link „Das war ich nicht“ gilt 7 Tage: er verwirft die Änderung, stellt diese Adresse wieder her und meldet alle Sitzungen ab.",
			"The link “This was not me” is valid for 7 days: it drops the change, restores this address and ends every session."),
		Subject: tr(lang, "Deine E-Mail-Adresse soll geändert werden", "Your e-mail address is about to change"),
		Heading: tr(lang, "Änderung der E-Mail-Adresse", "E-mail address change"),
		Paras: []string{
			tr(lang, "Hallo "+name+",", "Hello "+name+","),
			tr(lang, "für dein CON10ER-Konto wurde eine neue Adresse angegeben: "+newEmail+". Sie gilt erst, wenn sie über den Link in der Nachricht an die neue Adresse bestätigt wird; bis dahin bleibt diese Adresse gültig.",
				"A new address was entered for your CON10ER account: "+newEmail+". It only takes effect once it is confirmed with the link sent to the new address; until then this address stays valid."),
			tr(lang, "Die E-Mail-Adresse ist auch dein Anmeldename: nach der Bestätigung meldest du dich mit der neuen Adresse an.",
				"The e-mail address is also your login name: once confirmed, you sign in with the new address."),
			tr(lang, "Warst du das nicht? Klicke auf „Das war ich nicht“ und ändere danach dein Passwort.",
				"Was this not you? Click “This was not me” and change your password afterwards."),
		},
	}
}

// inviteMail invites a new person: the link sets the first password and
// confirms the address, which is also the login name.
func inviteMail(lang, name, email, from, link string) mailContent {
	intro := tr(lang, "für dich wurde ein Konto bei CON10ER angelegt.", "an account at CON10ER was created for you.")
	if from != "" {
		intro = tr(lang, from+" hat dich zu CON10ER eingeladen.", from+" invited you to CON10ER.")
	}
	return mailContent{Lang: lang, Event: "user.invite", Link: link,
		Subject: tr(lang, "Einladung zu CON10ER", "Invitation to CON10ER"),
		Heading: tr(lang, "Willkommen bei CON10ER", "Welcome to CON10ER"),
		Button:  tr(lang, "Passwort festlegen", "Set your password"),
		Paras: []string{
			tr(lang, "Hallo "+name+",", "Hello "+name+","),
			intro,
			tr(lang, "Du meldest dich mit deiner E-Mail-Adresse "+email+" an. Lege über den Link dein Passwort fest; damit ist die Adresse auch bestätigt.",
				"You sign in with your e-mail address "+email+". Use the link to set your password; this also confirms the address."),
		},
		Note: tr(lang, "Der Link gilt 7 Tage und nur einmal. Wenn du keine Einladung erwartet hast, ignoriere diese Nachricht.",
			"The link is valid for 7 days and works once. If you did not expect an invitation, ignore this message."),
	}
}

// cloudInviteMail tells the first person of a new workspace in CON10ER Cloud
// that it is ready.
func cloudInviteMail(lang, name, email, link string) mailContent {
	c := inviteMail(lang, name, email, "", link)
	c.Subject = tr(lang, "Dein Arbeitsbereich in der CON10ER Cloud ist bereit", "Your workspace in CON10ER Cloud is ready")
	c.Heading = c.Subject
	c.Paras[1] = tr(lang, "dein Arbeitsbereich in der CON10ER Cloud ist bereit. Lege nur noch dein Passwort fest, dann startest du deine erste App.",
		"your workspace in CON10ER Cloud is ready. Just set your password, then start your first app.")
	c.Paras[2] = tr(lang, "Du meldest dich mit deiner E-Mail-Adresse "+email+" an. Mit dem Link ist sie auch bestätigt.",
		"You sign in with your e-mail address "+email+". The link confirms it as well.")
	c.Note = tr(lang, "Der Link gilt 7 Tage und nur einmal. Wenn du nichts bestellt hast, ignoriere diese Nachricht.",
		"The link is valid for 7 days and works once. If you did not order anything, ignore this message.")
	return c
}

// resetMail carries a password reset link.
func resetMail(lang, name, link string) mailContent {
	return mailContent{Lang: lang, Event: "user.password.reset", Link: link,
		Subject: tr(lang, "Neues Passwort für CON10ER festlegen", "Set a new password for CON10ER"),
		Heading: tr(lang, "Passwort zurücksetzen", "Reset your password"),
		Button:  tr(lang, "Neues Passwort festlegen", "Set a new password"),
		Paras: []string{
			tr(lang, "Hallo "+name+",", "Hello "+name+","),
			tr(lang, "für dein CON10ER-Konto wurde ein neues Passwort angefordert. Über den Link legst du es fest; danach sind alle Sitzungen beendet und dein zweiter Faktor wird bei der nächsten Anmeldung wie gewohnt abgefragt.",
				"A new password was requested for your CON10ER account. Use the link to set it; afterwards every session is ended and your second factor is asked for at the next sign-in as usual."),
		},
		Note: tr(lang, "Der Link gilt eine Stunde und nur einmal. Wenn du das nicht warst, ignoriere diese Nachricht: dein Passwort bleibt unverändert.",
			"The link is valid for one hour and works once. If this was not you, ignore this message: your password stays unchanged."),
	}
}

// securityMail is a mandatory notice about a change to the account.
func securityMail(lang, name, what string, facts [][2]string, link string) mailContent {
	if lang != "en" && what != "" {
		// German letters go on in lower case after "Hallo …,".
		r := []rune(what)
		what = strings.ToLower(string(r[0])) + string(r[1:])
	}
	return mailContent{Lang: lang, Event: "user.security", Link: link, Facts: facts,
		Button:  tr(lang, "Persönliche Einstellungen öffnen", "Open personal settings"),
		Subject: tr(lang, "Sicherheitshinweis zu deinem CON10ER-Konto", "Security notice for your CON10ER account"),
		Heading: tr(lang, "Sicherheitshinweis", "Security notice"),
		Paras: []string{
			tr(lang, "Hallo "+name+",", "Hello "+name+","),
			what,
			tr(lang, "Warst du das nicht? Ändere sofort dein Passwort, beende unbekannte Sitzungen und informiere einen Administrator.",
				"Was this not you? Change your password at once, end unknown sessions and inform an administrator."),
		},
		Note: tr(lang, "Sicherheitshinweise lassen sich nicht abbestellen.", "Security notices cannot be switched off."),
	}
}

// notificationMail wraps an event message for one person.
func notificationMail(lang, name string, m message, link string) mailContent {
	paras := []string{tr(lang, "Hallo "+name+",", "Hello "+name+",")}
	for _, p := range strings.Split(strings.TrimSpace(m.body), "\n") {
		if p = strings.TrimSpace(p); p != "" {
			paras = append(paras, p)
		}
	}
	return mailContent{Lang: lang, Event: m.event, Link: link,
		Subject: m.title, Heading: m.title, Paras: paras,
		Button: tr(lang, "In CON10ER öffnen", "Open in CON10ER"),
		Note: tr(lang, "Du erhältst diese Nachricht, weil du sie unter Einstellungen › Persönlich › Meine Benachrichtigungen eingeschaltet hast.",
			"You receive this message because you switched it on under Settings › Personal › My notifications."),
	}
}
