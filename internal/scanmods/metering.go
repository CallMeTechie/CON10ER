package scanmods

import (
	"time"

	"github.com/callmetechie/con10er/internal/store"
)

// Behaviour when the quota of the licence is used up (setting of the operator).
const (
	// EmptyOverdraft lets deploy checks go on up to +10 % of the quota; the
	// extra scans are marked in the billing export.
	EmptyOverdraft = "overdraft"
	// EmptyUnchecked lets deploys go on at once without a check.
	EmptyUnchecked = "unchecked"
)

// OverdraftPercent is how far deploy checks may exceed an empty quota.
const OverdraftPercent = 10

// PackValidity is how long a pack of scans is valid.
const PackValidity = 365 * 24 * time.Hour

// Refusal reasons of Gate.
const (
	ReasonLicence    = "licence"
	ReasonNoAccess   = "no_access"
	ReasonNotBooked  = "not_booked"
	ReasonQuotaEmpty = "quota_empty"
	ReasonCapReached = "cap_reached"
)

// GateInput is everything Gate needs to decide about one scan.
type GateInput struct {
	Module string
	Source string
	// Licensed is the flag of the module in the licence.
	Licensed bool
	// Quota of the licence (-1 unlimited) and the scans counted in the
	// current period (all tenants).
	Quota int
	Used  int
	// EmptyQuota is the operator's setting (EmptyOverdraft or EmptyUnchecked).
	EmptyQuota string
	// OwnTenant: the operator's own tenant always uses the modules of the
	// licence for free, without booking.
	OwnTenant bool
	// Offer of the operator for the tenant (nil: none, i.e. no access).
	Offer *store.ModuleOffer
	// MonthBilledCents is what the tenant's per-scan scans of this module
	// cost this month so far.
	MonthBilledCents int
	// FreeRecheck: the check right after a fix by the assistant.
	FreeRecheck bool
	Now         time.Time
}

// Decision is the outcome of Gate.
type Decision struct {
	// Allowed: the scan runs.
	Allowed bool
	// Unchecked: a deploy goes on without this check (quota empty).
	Unchecked bool
	// Reason of a refusal or of Unchecked.
	Reason  string
	Message string
	// Billable: the scan is billed to the tenant at PriceCents.
	Billable   bool
	PriceCents int
	// Counted: the scan counts against the quota of the licence.
	Counted bool
	// Overdraft: the quota was already used up (deploy checks only).
	Overdraft  bool
	FreeReason string
	// Remaining scans of the quota before this one (-1 unlimited).
	Remaining int
}

// Booked reports whether an offer is booked at now (a cancelled booking
// runs until its end).
func Booked(o *store.ModuleOffer, now time.Time) bool {
	return o != nil && o.Booked && (o.CancelAt == nil || now.Before(*o.CancelAt))
}

// OverdraftLimit is the most scans a quota allows with overdraft.
func OverdraftLimit(quota int) int {
	if quota <= 0 {
		return 0
	}
	return quota + (quota*OverdraftPercent+99)/100
}

// Gate decides whether a scan may run and how it counts.
func Gate(in GateInput) Decision {
	d := Decision{Remaining: -1}
	name := Name(in.Module)
	if !in.Licensed {
		d.Reason, d.Message = ReasonLicence, name+" ist nicht in der Lizenz dieser Installation enthalten."
		return d
	}
	mode := store.ModuleModeFree
	if !in.OwnTenant {
		if in.Offer == nil || in.Offer.Mode == store.ModuleModeNone || in.Offer.Mode == "" {
			d.Reason, d.Message = ReasonNoAccess, name+" bietet dein Betreiber nicht an."
			return d
		}
		if !Booked(in.Offer, in.Now) {
			d.Reason, d.Message = ReasonNotBooked, name+" ist nicht gebucht (Einstellungen › Mandant › Scanner)."
			return d
		}
		mode = in.Offer.Mode
	}
	if in.FreeRecheck {
		d.Allowed, d.FreeReason = true, "recheck"
		return d
	}
	d.Counted = true
	if in.Quota != -1 {
		d.Remaining = max(in.Quota-in.Used, 0)
		if d.Remaining <= 0 {
			deploy := in.Source == SourceDeploy
			switch {
			case deploy && in.EmptyQuota != EmptyUnchecked && in.Used < OverdraftLimit(in.Quota):
				d.Overdraft = true
			case deploy:
				d.Counted = false
				d.Unchecked, d.Reason = true, ReasonQuotaEmpty
				d.Message = "Das Kontingent für " + name + " ist aufgebraucht – das Deploy läuft ohne diese Prüfung („nicht geprüft“)."
				return d
			default:
				d.Counted = false
				d.Reason = ReasonQuotaEmpty
				d.Message = "Das Kontingent für " + name + " ist aufgebraucht. Neue Scan-Pakete gibt es im CON10ER-Shop; " +
					"Prüfungen beim Deploy laufen weiter, solange der Betreiber das erlaubt."
				return d
			}
		}
	}
	if mode == store.ModuleModePerScan {
		price := in.Offer.PriceCents
		if in.Offer.MonthlyCapCents > 0 && in.MonthBilledCents+price > in.Offer.MonthlyCapCents {
			if in.Source != SourceDeploy {
				d.Counted, d.Overdraft = false, false
				d.Reason = ReasonCapReached
				d.Message = "Die Obergrenze für " + name + " in diesem Monat ist erreicht; bis zum Monatsende läuft nur noch die Prüfung beim Deploy."
				return d
			}
			// Deploy checks go on; the cap holds, the tenant pays nothing more.
		} else {
			d.Billable, d.PriceCents = true, price
		}
	}
	d.Allowed = true
	return d
}

// QuotaSince is the start of the counting period of a quota: the later of
// when the quota was first seen and one pack validity ago.
func QuotaSince(firstSeen, now time.Time) time.Time {
	limit := now.Add(-PackValidity)
	if firstSeen.After(limit) {
		return firstSeen
	}
	return limit
}

// MonthStart is the first moment of the month of t (UTC).
func MonthStart(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
}

// NextMonth is the first moment of the month after t.
func NextMonth(t time.Time) time.Time { return MonthStart(t).AddDate(0, 1, 0) }

// FlatDue reports whether a flat rate is due for the month starting at
// month: the booking overlapped the month.
func FlatDue(o store.ModuleOffer, month time.Time) bool {
	if o.Mode != store.ModuleModeFlat || o.BookedAt == nil {
		return false
	}
	end := NextMonth(month)
	if !o.BookedAt.Before(end) {
		return false
	}
	if !o.Booked {
		return false
	}
	return o.CancelAt == nil || o.CancelAt.After(month)
}

// QuotaLevel returns 100, 80 or 0: how much of a quota is used.
func QuotaLevel(quota, used int) int {
	if quota <= 0 {
		return 0
	}
	switch {
	case used >= quota:
		return 100
	case used*100 >= quota*80:
		return 80
	}
	return 0
}
