package server

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/callmetechie/con10er/internal/store"
)

// Notifications of the Komplettsicherung: imports tell the tenant's admins
// and the people whose accounts came back; an operator exporting a single
// tenant tells that tenant; failures of automatic backups reach the
// channels and the admins.

const (
	eventFullBackupFailed      = "fullbackup.failed"
	eventFullBackupImported    = "fullbackup.imported"
	eventFullBackupCheckFailed = "fullbackup.check_failed"
)

// noticeFullBackup is the kind of user notices of the Komplettsicherung.
const noticeFullBackup = "fullbackup"

func (h *handlers) fbNotice(ctx context.Context, u store.User, tenant, ref string, data map[string]any) {
	b, _ := json.Marshal(data)
	n := store.UserNotice{ID: uuid.NewString(), UserID: u.ID, TenantID: tenant, Kind: noticeFullBackup, RefID: ref, Data: string(b),
		CreatedAt: time.Now().UTC()}
	if err := h.opts.Store.CreateUserNotice(store.Unscoped(ctx), n); err != nil {
		h.log.WarnContext(ctx, "storing a full backup notice failed", "error", err)
	}
}

func (h *handlers) fbTenantName(ctx context.Context, id string) string {
	if t, err := h.opts.Store.GetTenant(store.Unscoped(ctx), id); err == nil {
		return t.Name
	}
	return id
}

// fbNotifyFailure reports a failed (automatic) backup.
func (h *handlers) fbNotifyFailure(ctx context.Context, req fbExportRequest, rec store.FullBackupFile) {
	if req.Origin == "checkpoint" {
		return
	}
	tenant := rec.TenantID
	if tenant == "" {
		tenant = store.DefaultTenantID
	}
	h.notify(store.WithTenant(ctx, tenant), "", message{event: eventFullBackupFailed, severity: sevError,
		title: "Komplettsicherung fehlgeschlagen", body: rec.Name + ": " + rec.Error, link: "/backups?tab=complete"})
	if req.Origin != "auto" {
		return
	}
	admins, err := h.tenantAdminUsers(ctx, tenant)
	if err != nil {
		return
	}
	for _, u := range admins {
		h.fbNotice(ctx, u, tenant, rec.ID, map[string]any{"event": "failed", "file": rec.Name, "error": rec.Error})
		if u.EmailVerified() {
			lang := mailLang(u.Locale)
			h.mailLater(ctx, u.Email, mailContent{Lang: lang, Event: eventFullBackupFailed,
				Subject: tr(lang, "Komplettsicherung fehlgeschlagen", "Full backup failed"),
				Heading: tr(lang, "Die automatische Komplettsicherung ist fehlgeschlagen", "The automatic full backup failed"),
				Paras:   []string{rec.Error},
				Button:  tr(lang, "Komplettsicherung öffnen", "Open full backup"), Link: h.link(ctx, "/backups?tab=complete")})
		}
	}
}

// fbNotifyTenantExported tells a tenant that the operator exported it.
func (h *handlers) fbNotifyTenantExported(ctx context.Context, req fbExportRequest, rec store.FullBackupFile) {
	admins, err := h.tenantAdminUsers(ctx, rec.TenantID)
	if err != nil {
		return
	}
	for _, u := range admins {
		if u.ID == req.CreatedByID {
			continue
		}
		h.fbNotice(ctx, u, rec.TenantID, rec.ID, map[string]any{"event": "exported", "file": rec.Name, "by": req.CreatedBy,
			"withData": rec.WithData})
		if u.EmailVerified() {
			lang := mailLang(u.Locale)
			h.mailLater(ctx, u.Email, mailContent{Lang: lang, Event: "fullbackup.exported",
				Subject: tr(lang, "Dein Mandant wurde exportiert", "Your tenant was exported"),
				Heading: tr(lang, "Der Betreiber hat eine Komplettsicherung deines Mandanten erstellt",
					"The operator created a full backup of your tenant"),
				Facts: [][2]string{{tr(lang, "Wer", "Who"), req.CreatedBy}, {tr(lang, "Datei", "File"), rec.Name},
					{tr(lang, "Mit Daten", "With data"), tr(lang, map[bool]string{true: "ja", false: "nein"}[rec.WithData],
						map[bool]string{true: "yes", false: "no"}[rec.WithData])}},
				Note: tr(lang, "Der Eintrag steht auch im Audit-Log deines Mandanten.", "The entry is also in your tenant's audit log.")})
		}
	}
}

// fbNotifyImport tells the tenant's admins and the people whose accounts
// came back; it records who was told in the report.
func (h *handlers) fbNotifyImport(ctx context.Context, imp *fbImport, res *fbApplyResult) {
	tenant := imp.settings.Tenants["t0"]
	tname := h.fbTenantName(ctx, tenant)
	s := imp.report.Summary
	what := fmt.Sprintf("%s hat die Sicherung %s eingespielt (%s): %d neu, %d ersetzt, %s gelöst, %s.", imp.userName,
		imp.run.FileName, fbModeLabel(imp.settings.Mode), s.New, s.Replace,
		fbCount(s.Conflicts, "Konflikt", "Konflikte"), fbCount(imp.report.warnings(), "Hinweis", "Hinweise"))
	h.notify(store.WithTenant(ctx, tenant), "", message{event: eventFullBackupImported, severity: sevInfo,
		title: "Sicherung eingespielt", body: what, link: "/backups/import/" + imp.run.ID})
	if admins, err := h.tenantAdminUsers(ctx, tenant); err == nil && len(admins) > 0 {
		for _, u := range admins {
			h.fbNotice(ctx, u, tenant, imp.run.ID, map[string]any{"event": "imported", "run": imp.run.ID, "file": imp.run.FileName, "by": imp.userName,
				"mode": imp.settings.Mode, "new": s.New, "replaced": s.Replace, "conflicts": s.Conflicts, "notes": imp.report.warnings()})
			if u.EmailVerified() && u.ID != imp.userID {
				lang := mailLang(u.Locale)
				h.mailLater(ctx, u.Email, mailContent{Lang: lang, Event: eventFullBackupImported,
					Subject: tr(lang, "Sicherung eingespielt", "Backup imported"),
					Heading: tr(lang, "Eine Sicherung wurde in "+tname+" eingespielt", "A backup was imported into "+tname),
					Paras:   []string{what}, Button: tr(lang, "Bericht ansehen", "View report"), Link: h.link(ctx, "/backups/import/"+imp.run.ID)})
			}
		}
		imp.report.Notified = append(imp.report.Notified, fbNotified{Kind: "admins", Name: tname, Where: "inbox+mail", What: what})
	}
	for _, r := range res.newUsers {
		u, err := h.opts.Store.GetUserByUsername(store.Unscoped(ctx), r.Str("username"))
		if err != nil {
			continue
		}
		msg := "Dein Konto bei " + tname + " ist wieder da. Du meldest dich wie früher an."
		h.fbNotice(ctx, u, tenant, imp.run.ID, map[string]any{"event": "account_restored", "tenant": tname})
		if u.Email != "" && u.EmailVerified() {
			lang := mailLang(u.Locale)
			h.mailLater(ctx, u.Email, mailContent{Lang: lang, Event: "fullbackup.account_restored",
				Subject: tr(lang, "Dein Konto ist wieder da", "Your account is back"),
				Heading: tr(lang, "Dein Konto bei "+tname+" ist wieder da", "Your account at "+tname+" is back"),
				Paras: []string{tr(lang, "Du meldest dich wie früher an – mit deinem Passwort und deinem zweiten Faktor.",
					"Sign in as before – with your password and your second factor.")},
				Button: tr(lang, "Anmelden", "Sign in"), Link: h.link(ctx, "/login")})
		}
		imp.report.Notified = append(imp.report.Notified, fbNotified{Kind: "user", Name: displayName(u), Where: "mail", What: msg})
	}
	if t, err := h.opts.Store.GetTenant(store.Unscoped(ctx), tenant); err == nil && t.ParentID != "" {
		imp.report.Notified = append(imp.report.Notified, fbNotified{Kind: "provider", Name: h.fbTenantName(ctx, t.ParentID), Where: "audit",
			What: "Nur der Eintrag im Audit-Log des Unter-Mandanten – keine Inhalte."})
	}
}

func fbModeLabel(m string) string {
	switch m {
	case fbModeMissing:
		return "Nur fehlende"
	case fbModeCopy:
		return "Als Kopie"
	}
	return "Ersetzen"
}

// fbRemindTenant reminds the admins of a tenant without automatic full
// backup (operator, "Erinnern").
func (h *handlers) fbRemindTenant(ctx context.Context, tenant, by string) (int, error) {
	admins, err := h.tenantAdminUsers(ctx, tenant)
	if err != nil {
		return 0, err
	}
	for _, u := range admins {
		h.fbNotice(ctx, u, tenant, "", map[string]any{"event": "reminder", "by": by})
		if u.EmailVerified() {
			lang := mailLang(u.Locale)
			h.mailLater(ctx, u.Email, mailContent{Lang: lang, Event: "fullbackup.reminder",
				Subject: tr(lang, "Komplettsicherung einrichten", "Set up full backup"),
				Heading: tr(lang, "Dein Mandant hat noch keine automatische Komplettsicherung",
					"Your tenant has no automatic full backup yet"),
				Paras: []string{tr(lang, "Unter Backups › Komplettsicherung legst du eine Passphrase fest und wählst ein Backup-Ziel – "+
					"dann sichert CON10ER jede Nacht alles in eine verschlüsselte Datei.",
					"Under Backups › Full backup, set a passphrase and choose a backup target – CON10ER then saves everything "+
						"into one encrypted file every night.")},
				Button: tr(lang, "Einrichten", "Set up"), Link: h.link(ctx, "/backups?tab=complete")})
		}
	}
	return len(admins), nil
}

// fbCount writes "1 Hinweis" or "3 Hinweise".
func fbCount(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}
