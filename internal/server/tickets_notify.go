package server

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/callmetechie/con10er/internal/store"
)

// Notices and e-mails about support requests (0.6.0): in the Eingang of
// the people concerned and, when they want it (Meine Benachrichtigungen ›
// Support-Anfragen), by e-mail through this installation's own system mail,
// with the name of the provider or operator, never through con10er.com.

// ticketEvent is something that happened on a request.
type ticketEvent struct {
	// kind: created, reply, forwarded, returned, escalated, closed,
	// reopened, vendor_reply, remote_request, vendor_failed, vendor_closed.
	kind  string
	actor store.User
	text  string
	// level: where it happened or, for created/forwarded/returned, the
	// level that has the request now.
	level           string
	notifyRequester bool
	target          string
	org             string
	vendor          bool // a released answer of the vendor
}

const (
	noticeForRequester = "requester"
	noticeForAdmin     = "admin"
)

// ticketRecipients decides who hears about an event, and in which role.
func (h *handlers) ticketRecipients(ctx context.Context, t store.Ticket, lv *ticketLevels, ev ticketEvent) map[string]string {
	out := map[string]string{}
	add := func(people []store.User, role string) {
		for _, u := range people {
			if u.ID != ev.actor.ID || ev.actor.ID == "" {
				if _, ok := out[u.ID]; !ok {
					out[u.ID] = role
				}
			}
		}
	}
	requester := func() {
		if t.RequesterID != ev.actor.ID {
			out[t.RequesterID] = noticeForRequester
		}
	}
	levelPeople := func(level string) []store.User {
		if level == store.TicketLevelVendor {
			level = store.TicketLevelServer
		}
		if s := lv.step(level); s != nil {
			return s.people
		}
		return lv.members[level]
	}
	// involved are the admins below a level who wrote on the request.
	involved := func(below string) {
		msgs, err := h.opts.Store.TicketMessages(store.Unscoped(ctx), t.ID)
		if err != nil {
			return
		}
		seen := map[string]bool{}
		for _, m := range msgs {
			if m.AuthorID == "" || m.AuthorID == t.RequesterID || seen[m.AuthorID] ||
				store.TicketLevelRank(m.Level) >= store.TicketLevelRank(below) || m.Level == store.TicketLevelUser {
				continue
			}
			seen[m.AuthorID] = true
			if u, err := h.opts.Store.GetUser(store.Unscoped(ctx), m.AuthorID); err == nil {
				add([]store.User{u}, noticeForAdmin)
			}
		}
	}
	switch ev.kind {
	case "created":
		out[t.RequesterID] = noticeForRequester
		add(levelPeople(ev.level), noticeForAdmin)
	case "reply":
		if ev.level == store.TicketLevelUser {
			add(levelPeople(t.Level), noticeForAdmin)
		} else {
			requester()
			involved(ev.level)
		}
	case "forwarded", "returned":
		add(levelPeople(ev.level), noticeForAdmin)
		if ev.notifyRequester {
			requester()
		}
	case "escalated":
		if ev.notifyRequester {
			requester()
			involved(store.TicketLevelServer)
		}
	case "closed", "reopened":
		if ev.actor.ID == t.RequesterID {
			add(levelPeople(t.Level), noticeForAdmin)
		} else {
			requester()
		}
	case "vendor_reply", "remote_request", "vendor_failed", "vendor_closed":
		add(levelPeople(store.TicketLevelServer), noticeForAdmin)
	}
	return out
}

// ticketNotify records notices and sends e-mails about an event.
func (h *handlers) ticketNotify(ctx context.Context, t store.Ticket, lv *ticketLevels, ev ticketEvent) {
	if h.opts.Store == nil || lv == nil {
		return
	}
	uctx := store.Unscoped(ctx)
	brand := ""
	if lv.provider != nil {
		brand = lv.provider.Name
	}
	for id, role := range h.ticketRecipients(ctx, t, lv, ev) {
		u, err := h.opts.Store.GetUser(uctx, id)
		if err != nil || u.Disabled {
			continue
		}
		data, _ := json.Marshal(map[string]any{"number": t.Number, "subject": t.Subject, "event": ev.kind, "by": ticketActorName(ev),
			"role": role, "level": ev.level, "target": ev.target, "org": ev.org, "text": truncate(ev.text, 200)})
		n := store.UserNotice{ID: uuid.NewString(), UserID: u.ID, TenantID: t.TenantID, Kind: store.NoticeSupportRequest, RefID: t.ID,
			Data: string(data), CreatedAt: time.Now().UTC()}
		if err := h.opts.Store.CreateUserNotice(uctx, n); err != nil {
			h.log.WarnContext(ctx, "storing a support notice failed", "error", err)
		}
		if u.EmailVerified() && prefsOf(u).SupportRequests {
			lang := mailLang(u.Locale)
			path := "/help/inbox/" + strconv.FormatInt(t.Number, 10)
			if role == noticeForRequester {
				path = "/help/requests/" + strconv.FormatInt(t.Number, 10)
			}
			h.mailLater(ctx, u.Email, ticketMail(lang, displayName(u), role, t, ev, lv, brand, h.link(ctx, path)))
		}
	}
}

func ticketActorName(ev ticketEvent) string {
	if ev.org != "" && ev.kind == "escalated" {
		return ev.org
	}
	if n := displayName(ev.actor); n != "" {
		return n
	}
	return ev.actor.DisplayName
}

// levelName names a level for a mail ("den Admins von Kanzlei Weber").
func levelName(lang, level string, lv *ticketLevels) string {
	switch level {
	case store.TicketLevelTenant:
		return tr(lang, "den Admins von "+lv.tenant.Name, "the administrators of "+lv.tenant.Name)
	case store.TicketLevelProvider:
		if lv.provider != nil {
			return lv.provider.Name
		}
	case store.TicketLevelVendor:
		return tr(lang, "dem Hersteller (CON10ER)", "the vendor (CON10ER)")
	}
	return tr(lang, "dem Betreiber dieses Servers", "the operator of this server")
}

func topicLabel(lang, topic string) string {
	switch topic {
	case "access":
		return tr(lang, "Zugriff & Rechte", "Access & permissions")
	case "containers":
		return tr(lang, "Container & Stacks", "Containers & stacks")
	case "backups":
		return "Backups"
	}
	return tr(lang, "Sonstiges", "Other")
}

// ticketMail is the e-mail about an event for one person.
func ticketMail(lang, name, role string, t store.Ticket, ev ticketEvent, lv *ticketLevels, brand, link string) mailContent {
	num := ticketRef(t)
	subj := "„" + t.Subject + "“"
	if lang == "en" {
		subj = "\"" + t.Subject + "\""
	}
	by := ticketActorName(ev)
	c := mailContent{Lang: lang, Event: "support.request." + ev.kind, Link: link, Brand: brand,
		Button: tr(lang, "In CON10ER öffnen", "Open in CON10ER"),
		Paras:  []string{tr(lang, "Hallo "+name+",", "Hello "+name+",")},
		Note: tr(lang, "Diese E-Mail kommt von eurem CON10ER-Server (E-Mail-Versand des Betreibers), nicht von con10er.com. Ob du sie bekommst, stellst du unter Meine Benachrichtigungen ein.",
			"This e-mail comes from your CON10ER server (the operator's mail delivery), not from con10er.com. Choose under My notifications whether you get it."),
	}
	quote := truncate(strings.TrimSpace(ev.text), 600)
	switch ev.kind {
	case "created":
		if role == noticeForRequester {
			c.Subject = tr(lang, "Anfrage "+num+" erhalten: "+t.Subject, "Request "+num+" received: "+t.Subject)
			c.Heading = tr(lang, "Wir haben deine Anfrage "+num+" erhalten", "We received your request "+num)
			c.Paras = append(c.Paras, tr(lang, "deine Anfrage ist bei "+levelName(lang, ev.level, lv)+" angekommen. Du musst nichts weiter tun – Antworten bekommst du in CON10ER unter Hilfe & Support › Anfragen und im Eingang.",
				"your request reached "+levelName(lang, ev.level, lv)+". You need not do anything else – answers arrive in CON10ER under Help & support › Requests and in the inbox."))
			c.Facts = [][2]string{{tr(lang, "Nummer", "Number"), num}, {tr(lang, "Thema", "Topic"), topicLabel(lang, t.Topic)},
				{tr(lang, "Betreff", "Subject"), t.Subject}}
		} else {
			c.Subject = tr(lang, "Neue Anfrage "+num+" von "+by+": "+t.Subject, "New request "+num+" from "+by+": "+t.Subject)
			c.Heading = tr(lang, "Neue Anfrage "+num, "New request "+num)
			c.Paras = append(c.Paras, tr(lang, by+" ("+lv.tenant.Name+") braucht Hilfe bei "+subj+":", by+" ("+lv.tenant.Name+") needs help with "+subj+":"))
			c.Quote = quote
			c.Facts = [][2]string{{tr(lang, "Thema", "Topic"), topicLabel(lang, t.Topic)}}
		}
	case "forwarded", "returned":
		if role == noticeForRequester {
			c.Subject = tr(lang, "Deine Anfrage "+num+" wurde weitergegeben", "Your request "+num+" was handed on")
			c.Heading = c.Subject
			c.Paras = append(c.Paras, tr(lang, by+" hat deine Anfrage "+subj+" an "+ev.target+" weitergegeben. Du musst nichts tun.",
				by+" handed your request "+subj+" on to "+ev.target+". You need not do anything."))
		} else {
			if ev.kind == "returned" {
				c.Subject = tr(lang, "Anfrage "+num+" zurück an dich: "+t.Subject, "Request "+num+" back with you: "+t.Subject)
			} else {
				c.Subject = tr(lang, "Anfrage "+num+" an dich weitergegeben: "+t.Subject, "Request "+num+" handed to you: "+t.Subject)
			}
			c.Heading = c.Subject
			c.Paras = append(c.Paras, tr(lang, by+" hat die Anfrage "+num+" "+subj+" an "+levelName(lang, ev.level, lv)+" gegeben:",
				by+" handed request "+num+" "+subj+" to "+levelName(lang, ev.level, lv)+":"))
			c.Quote = quote
		}
	case "reply":
		if role == noticeForRequester {
			c.Subject = tr(lang, "Neue Antwort auf deine Anfrage "+num, "New answer to your request "+num)
			c.Heading = c.Subject
			c.Paras = append(c.Paras, tr(lang, by+" hat auf deine Anfrage "+num+" "+subj+" geantwortet:", by+" answered your request "+num+" "+subj+":"))
		} else {
			c.Subject = tr(lang, "Neue Nachricht zu Anfrage "+num, "New message on request "+num)
			c.Heading = c.Subject
			c.Paras = append(c.Paras, tr(lang, by+" hat zur Anfrage "+num+" "+subj+" geschrieben:", by+" wrote on request "+num+" "+subj+":"))
		}
		c.Quote = quote
	case "escalated":
		c.Subject = tr(lang, "Anfrage "+num+": "+by+" hat den Hersteller eingeschaltet", "Request "+num+": "+by+" called in the vendor")
		c.Heading = c.Subject
		c.Paras = append(c.Paras, tr(lang, by+" hat den Hersteller (CON10ER) zu "+subj+" eingeschaltet. Antworten kommen hierher zurück; du musst nichts tun.",
			by+" called in the vendor (CON10ER) on "+subj+". Answers come back here; you need not do anything."))
	case "closed":
		c.Subject = tr(lang, "Anfrage "+num+" ist erledigt", "Request "+num+" is done")
		c.Heading = c.Subject
		c.Paras = append(c.Paras, tr(lang, by+" hat die Anfrage "+subj+" als erledigt markiert.", by+" marked the request "+subj+" as done."))
	case "reopened":
		c.Subject = tr(lang, "Anfrage "+num+" ist wieder offen", "Request "+num+" is open again")
		c.Heading = c.Subject
		c.Paras = append(c.Paras, tr(lang, by+" hat die Anfrage "+subj+" wieder geöffnet.", by+" opened the request "+subj+" again."))
	case "vendor_reply":
		c.Subject = tr(lang, "Antwort des Herstellers zu Anfrage "+num, "Answer of the vendor on request "+num)
		c.Heading = c.Subject
		c.Paras = append(c.Paras, tr(lang, by+" (CON10ER Hersteller-Support) hat zu "+subj+" geantwortet:", by+" (CON10ER vendor support) answered on "+subj+":"))
		c.Quote = quote
		c.Paras2(tr(lang, "Du entscheidest, was du an "+t.RequesterName+" weitergibst.", "You decide what you pass on to "+t.RequesterName+"."))
	case "remote_request":
		c.Subject = tr(lang, "Der Hersteller bittet um Fernsupport (Anfrage "+num+")", "The vendor asks for remote support (request "+num+")")
		c.Heading = c.Subject
		c.Paras = append(c.Paras, tr(lang, by+" (CON10ER Hersteller-Support) möchte sich zu "+subj+" deine Installation ansehen. Ohne deine Freigabe kommt niemand hinein.",
			by+" (CON10ER vendor support) would like to look at your installation about "+subj+". Nobody gets in without your grant."))
		c.Quote = quote
		c.Button = tr(lang, "Anfrage öffnen und Zugang freigeben", "Open the request and grant access")
	case "vendor_failed", "vendor_closed":
		if ev.kind == "vendor_closed" {
			c.Subject = tr(lang, "Der Hersteller hat Anfrage "+num+" geschlossen", "The vendor closed request "+num)
		} else {
			c.Subject = tr(lang, "Weitergabe an den Hersteller fehlgeschlagen (Anfrage "+num+")", "Hand-over to the vendor failed (request "+num+")")
		}
		c.Heading = c.Subject
		c.Quote = quote
	}
	return c
}

// Paras2 appends a paragraph after the quote (as small print).
func (c *mailContent) Paras2(text string) {
	if c.Note != "" {
		c.Note = text + " " + c.Note
		return
	}
	c.Note = text
}
