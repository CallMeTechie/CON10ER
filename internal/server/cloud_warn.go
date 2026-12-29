package server

import (
	"context"
	"strings"
	"time"

	"github.com/callmetechie/con10er/internal/store"
)

// Mails before the deletion of a cancelled cloud tenant. CON10ER deletes, so
// CON10ER alone warns: the admins of the tenant and the contract partner the
// shop has named, every address once per stage. A mail counts when the mail
// server has accepted it; what failed is tried again every hour. Nobody's
// tenant goes before the date their mail names (cloudUnwarned), whatever the
// shop, the mail server or this server did in between.

const (
	cloudStageEarly = "7d"
	cloudStageLate  = "1d"
	// cloudWarnTimeout bounds one round of mails.
	cloudWarnTimeout = 30 * time.Minute
)

// cloudPerson is somebody who must know about a deletion.
type cloudPerson struct {
	key      string // CloudDeleteMail.Person
	email    string
	lang, tz string
	// admin: has an account in the tenant. The contract partner may have none.
	admin bool
}

// cloudPeople are the people to warn: the admins with an address and the
// contract partner, unless an admin has the same address.
func (h *handlers) cloudPeople(ctx context.Context, c store.CloudTenant) ([]cloudPerson, error) {
	admins, err := h.tenantAdminUsers(ctx, c.TenantID)
	if err != nil {
		return nil, err
	}
	contact := strings.TrimSpace(c.ContactEmail)
	var out []cloudPerson
	for _, u := range admins {
		email := strings.TrimSpace(u.Email)
		if email == "" {
			continue // sees the notice in the inbox
		}
		if strings.EqualFold(email, contact) {
			contact = ""
		}
		out = append(out, cloudPerson{key: u.ID, email: email, lang: mailLang(u.Locale), tz: u.Timezone, admin: true})
	}
	if contact != "" {
		out = append(out, cloudPerson{key: "contact:" + strings.ToLower(contact), email: contact, lang: mailLang(c.ContactLang)})
	}
	return out, nil
}

// cloudWarnStep is the mail due for a person at now: its stage ("" = none)
// and the date it names. Who has heard nothing by the day before gets the
// full seven days from now on.
func cloudWarnStep(sent []store.CloudDeleteMail, person string, deleteAt, now time.Time) (string, time.Time) {
	left := deleteAt.Sub(now)
	early, late := false, false
	for _, m := range sent {
		// A mail about an earlier date says nothing about this one.
		if m.Person != person || m.DeleteAt.Before(deleteAt) {
			continue
		}
		early = true
		late = late || m.Stage == cloudStageLate
	}
	switch {
	case left > cloudReminderEarly:
		return "", time.Time{}
	case !early && left <= cloudReminderLate:
		return cloudStageEarly, now.Add(cloudReminderEarly).Truncate(time.Microsecond)
	case !early:
		return cloudStageEarly, deleteAt
	case !late && left > 0 && left <= cloudReminderLate:
		return cloudStageLate, deleteAt
	}
	return "", time.Time{}
}

// cloudUnwarned reports whether somebody has not been told that the tenant
// is deleted by now, or whether there is nobody to tell.
func (h *handlers) cloudUnwarned(ctx context.Context, c store.CloudTenant, now time.Time) (bool, error) {
	people, err := h.cloudPeople(ctx, c)
	if err != nil {
		return true, err
	}
	sent, err := h.opts.Store.ListCloudDeleteMails(store.Unscoped(ctx), c.TenantID)
	if err != nil {
		return true, err
	}
	for _, p := range people {
		told := false
		for _, m := range sent {
			told = told || (m.Person == p.key && !m.DeleteAt.Before(*c.DeleteAt) && !m.DeleteAt.After(now))
		}
		if !told {
			return true, nil
		}
	}
	return len(people) == 0, nil
}

// cloudWarn sends the mails that are due. It does not hold h.cloud.tenants:
// a slow mail server must not block the shop.
func (h *handlers) cloudWarn(ctx context.Context, now time.Time) {
	ctx, cancel := context.WithTimeout(ctx, cloudWarnTimeout)
	defer cancel()
	uctx := store.Unscoped(ctx)
	list, err := h.opts.Store.ListCloudTenants(uctx, store.CloudTenantFilter{State: store.CloudReadOnly})
	if err != nil {
		h.log.WarnContext(ctx, "cloud deletion mails", "error", err)
		return
	}
	for _, c := range list {
		if c.DeleteAt == nil || c.DeleteAt.Sub(now) > cloudReminderEarly {
			continue
		}
		if err := h.cloudWarnTenant(ctx, c, now); err != nil {
			h.log.WarnContext(ctx, "cloud deletion mails", "tenant", c.TenantID, "error", err)
		}
	}
}

func (h *handlers) cloudWarnTenant(ctx context.Context, c store.CloudTenant, now time.Time) error {
	uctx := store.Unscoped(ctx)
	people, err := h.cloudPeople(ctx, c)
	if err != nil {
		return err
	}
	sent, err := h.opts.Store.ListCloudDeleteMails(uctx, c.TenantID)
	if err != nil {
		return err
	}
	for _, p := range people {
		stage, date := cloudWarnStep(sent, p.key, *c.DeleteAt, now)
		if stage == "" {
			continue
		}
		// Reactivated, deleted or another date meanwhile: the next round looks again.
		cur, err := h.opts.Store.GetCloudTenant(uctx, c.TenantID)
		if err != nil {
			return err
		}
		if cur.State != store.CloudReadOnly || cur.DeleteAt == nil || !cur.DeleteAt.Equal(*c.DeleteAt) {
			return nil
		}
		if err := h.sendSystemMail(ctx, p.email, h.cloudDeleteMail(ctx, c, p, stage, date)); err != nil {
			h.log.WarnContext(ctx, "cloud deletion mail failed, tried again within the hour", "tenant", c.TenantID, "stage", stage, "error", err)
			continue
		}
		if err := h.opts.Store.PutCloudDeleteMail(uctx, c.TenantID, store.CloudDeleteMail{Person: p.key, Stage: stage, DeleteAt: date, SentAt: now}); err != nil {
			return err
		}
		if !date.Equal(*c.DeleteAt) {
			if err := h.cloudPostpone(ctx, c.TenantID, *c.DeleteAt, date); err != nil {
				return err
			}
			c.DeleteAt = &date
		}
	}
	return nil
}

// cloudPostpone moves the deletion to the date a late mail names.
func (h *handlers) cloudPostpone(ctx context.Context, id string, from, to time.Time) error {
	h.cloud.tenants.Lock()
	defer h.cloud.tenants.Unlock()
	uctx := store.Unscoped(ctx)
	c, err := h.opts.Store.GetCloudTenant(uctx, id)
	if err != nil {
		return err
	}
	if c.State != store.CloudReadOnly || c.DeleteAt == nil || !c.DeleteAt.Equal(from) {
		return nil
	}
	if c.ReadOnlyUntil != nil && c.ReadOnlyUntil.Before(to) {
		c.ReadOnlyUntil = &to
	}
	c.DeleteAt, c.Reminded7dAt, c.Reminded1dAt = &to, nil, nil
	if err := h.opts.Store.UpdateCloudTenant(uctx, c); err != nil {
		return err
	}
	h.audit(ctx, auditEntry{Action: "cloud.tenant.update", ResourceType: "tenant", ResourceID: c.TenantID, ResourceName: c.Name,
		Outcome: outcomeSuccess, Details: map[string]any{"deleteAt": to, "reason": "Löschung verschoben: Die Ankündigung per E-Mail ging erst jetzt raus"}})
	return nil
}

// cloudDeleteMail is the mail to a person before the deletion at date.
func (h *handlers) cloudDeleteMail(ctx context.Context, c store.CloudTenant, p cloudPerson, stage string, date time.Time) mailContent {
	lang := p.lang
	when := mailTime(date, lang, p.tz)
	day, _, _ := strings.Cut(when, ",")
	account := h.cloudUpgradeURL()
	if lang == "en" {
		account = h.shopBase() + strings.Replace(cloudShopAccountPath, "/de/", "/en/", 1)
	}
	// Who has no own hosts never reads of servers.
	u, err := h.opts.Store.CloudUsageOf(store.Unscoped(ctx), c.TenantID)
	own := func(de, en string) string {
		if err == nil && u.Hosts == 0 {
			return ""
		}
		return tr(lang, de, en)
	}
	subject := tr(lang, "Dein CON10ER-Cloud-Arbeitsbereich wird am "+day+" gelöscht", "Your CON10ER Cloud workspace will be deleted on "+day)
	if stage == cloudStageLate {
		subject = tr(lang, "Morgen wird dein CON10ER-Cloud-Arbeitsbereich gelöscht", "Your CON10ER Cloud workspace will be deleted tomorrow")
	}
	out := mailContent{Lang: lang, Event: "cloud.delete_reminder", Subject: subject, Heading: subject, Paras: []string{
		tr(lang, "Das Abo von „"+c.Name+"“ ist gekündigt. Am "+when+" löschen wir den Arbeitsbereich mit allen Daten und Sicherungen. Das lässt sich nicht rückgängig machen.",
			"The subscription of “"+c.Name+"” has ended. On "+when+" we delete the workspace with all data and backups. This cannot be undone."),
		tr(lang, "Willst du weitermachen? Dann klick bis dahin im Kundenbereich auf „Wieder aktivieren“: Deine Stacks und Daten sind sofort wieder da. "+account,
			"Want to go on? Choose “Reactivate” in your customer area before then: your stacks and data are back at once. "+account),
	}}
	if p.admin {
		out.Paras = append(out.Paras, tr(lang, "Lade vorher die Komplettsicherung herunter, wenn du CON10ER selbst betreiben oder später zurückkommen willst.",
			"Download the full backup before, if you want to run CON10ER yourself or come back later.")+own(
			" Deine Container auf deinen Servern laufen weiter.", " Your containers on your servers keep running."))
		out.Button, out.Link = tr(lang, "Komplettsicherung herunterladen", "Download the full backup"), h.link(ctx, "/backups?tab=complete")
		return out
	}
	out.Paras = append(out.Paras, tr(lang, "Brauchst du die Daten noch? Ein Administrator des Arbeitsbereichs kann vorher die Komplettsicherung herunterladen.",
		"Do you still need the data? An administrator of the workspace can download the full backup before.")+own(
		" Container auf euren eigenen Servern laufen weiter.", " Containers on your own servers keep running."))
	out.Button, out.Link = tr(lang, "Zum Kundenbereich", "Go to the customer area"), account
	return out
}
