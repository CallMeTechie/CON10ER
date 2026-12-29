package server

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/store"
)

const cloudDay = 24 * time.Hour

// warned notes that the first admin was told about the deletion date.
func (e *cloudTest) warned(t *testing.T, ct api.CloudTenant) {
	t.Helper()
	ctx := context.Background()
	c, err := e.db.GetCloudTenant(ctx, ct.TenantId)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.db.PutCloudDeleteMail(ctx, ct.TenantId, store.CloudDeleteMail{Person: ct.Admin.UserId, Stage: cloudStageEarly, DeleteAt: *c.DeleteAt,
		SentAt: c.DeleteAt.Add(-7 * cloudDay)}); err != nil {
		t.Fatal(err)
	}
}

// cancelled is a read-only tenant deleted at the returned date.
func (e *cloudTest) cancelled(t *testing.T, slug string, more map[string]any) (api.CloudTenant, time.Time) {
	t.Helper()
	ct, _ := e.order(t, cloudOrder(slug))
	del := time.Now().Add(30 * cloudDay).UTC().Truncate(time.Microsecond)
	e.patch(t, ct.TenantId, map[string]any{"state": "read_only", "readOnlyUntil": del, "deleteAt": del})
	if more != nil {
		e.patch(t, ct.TenantId, more)
	}
	return ct, del
}

func (e *cloudTest) run(at time.Time) {
	e.clock.set(at)
	e.h.cloudLifecycle(context.Background())
}

func (e *cloudTest) state(t *testing.T, id string) store.CloudTenant {
	t.Helper()
	c, err := e.db.GetCloudTenant(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// reminders are the deletion mails to an address.
func (e *cloudTest) reminders(addr string) []string {
	var out []string
	for _, m := range e.mb.to(addr) {
		if strings.Contains(m.body, "Wieder aktivieren") || strings.Contains(m.body, "Reactivate") {
			out = append(out, m.body)
		}
	}
	return out
}

// The contract partner and the admins get one mail per stage and address.
func TestCloudDeleteMailPeople(t *testing.T) {
	for name, tc := range map[string]struct {
		contact, lang string
		mails         map[string]int
	}{
		"same address":  {"IT@acme.example", "de", map[string]int{"it@acme.example": 1}},
		"other address": {"buchhaltung@acme.example", "en", map[string]int{"it@acme.example": 1, "buchhaltung@acme.example": 1}},
		"no shop":       {"", "", map[string]int{"it@acme.example": 1}},
	} {
		t.Run(name, func(t *testing.T) {
			e := newCloudTest(t, nil)
			ct, del := e.cancelled(t, "acme", map[string]any{"contactEmail": tc.contact, "contactLang": tc.lang})
			e.run(del.Add(-7 * cloudDay))
			e.run(del.Add(-6 * cloudDay))
			for addr, n := range tc.mails {
				got := e.reminders(addr)
				if len(got) != n {
					t.Errorf("7 days before: %d mails to %s, want %d", len(got), addr, n)
				}
			}
			if tc.lang == "en" {
				if m := e.reminders(tc.contact)[0]; !strings.Contains(m, "/en/konto/cloud") || strings.Contains(m, "/backups") {
					t.Errorf("mail to the contract partner: %s", m)
				}
			}
			e.run(del.Add(-time.Hour))
			e.run(del.Add(-time.Minute))
			for addr, n := range tc.mails {
				if got := len(e.reminders(addr)); got != 2*n {
					t.Errorf("1 day before: %d mails to %s, want %d", got, addr, 2*n)
				}
			}
			e.run(del)
			if c := e.state(t, ct.TenantId); c.State != store.CloudDeleted || c.ContactEmail != "" {
				t.Errorf("after the date: %s, contact %q", c.State, c.ContactEmail)
			}
		})
	}
}

// Without a delivered mail nothing is deleted, however long it takes; then
// everybody gets seven days.
func TestCloudDeleteWaitsForMail(t *testing.T) {
	e := newCloudTest(t, nil)
	ct, del := e.cancelled(t, "acme", map[string]any{"contactEmail": "chef@acme.example", "contactLang": "de"})
	e.mb.refuse("@")
	for _, before := range []time.Duration{7 * cloudDay, 3 * cloudDay, time.Hour, 0, -5 * cloudDay} {
		e.run(del.Add(-before))
	}
	if c := e.state(t, ct.TenantId); c.State != store.CloudReadOnly || !c.DeleteAt.Equal(del) {
		t.Fatalf("without a mail: %s at %v", c.State, c.DeleteAt)
	}
	var notices []map[string]any
	e.admin.do("GET", "/auth/me/notices", nil, &notices)
	if n := strings.Count(asJSON(notices), "delete_unwarned"); n != 1 {
		t.Errorf("%d notices for the operator", n)
	}
	// One address works again: the date moves, the other one still blocks.
	e.mb.refuse("chef@")
	back := del.Add(6 * cloudDay)
	e.run(back)
	next := back.Add(7 * cloudDay)
	if c := e.state(t, ct.TenantId); c.State != store.CloudReadOnly || !c.DeleteAt.Equal(next) || !c.ReadOnlyUntil.Equal(next) {
		t.Fatalf("after the late mail: %s at %v, want %v", c.State, c.DeleteAt, next)
	}
	if m := e.reminders("it@acme.example"); len(m) != 1 || !strings.Contains(m[0], next.Format("02.01.2006")) {
		t.Errorf("late mail: %q", m)
	}
	e.run(next.Add(time.Minute))
	if c := e.state(t, ct.TenantId); c.State != store.CloudReadOnly {
		t.Fatal("deleted although the contract partner knows nothing")
	}
	e.mb.refuse("")
	last := next.Add(time.Hour)
	e.run(last)
	e.run(last.Add(time.Hour)) // the admin hears about the new date as well
	for addr, n := range map[string]int{"chef@acme.example": 1, "it@acme.example": 2} {
		if got := len(e.reminders(addr)); got != n {
			t.Errorf("%d mails to %s, want %d", got, addr, n)
		}
	}
	e.run(last.Add(7*cloudDay - time.Minute))
	if c := e.state(t, ct.TenantId); c.State != store.CloudReadOnly {
		t.Fatal("deleted before the date of the mail")
	}
	e.run(last.Add(7 * cloudDay))
	if c := e.state(t, ct.TenantId); c.State != store.CloudDeleted {
		t.Fatalf("warned, but %s", c.State)
	}
}

// Nobody to tell: the operator decides.
func TestCloudDeleteWithoutAddress(t *testing.T) {
	e := newCloudTest(t, nil)
	ct, del := e.cancelled(t, "acme", nil)
	if _, err := e.db.Exec(sqlFor(e.db, `UPDATE users SET email = '' WHERE id = ?`), ct.Admin.UserId); err != nil {
		t.Fatal(err)
	}
	e.run(del.Add(time.Hour))
	if c := e.state(t, ct.TenantId); c.State != store.CloudReadOnly {
		t.Fatal("deleted without telling anybody")
	}
	if st := e.shop.do("DELETE", "/cloud/tenants/"+ct.TenantId, nil, nil); st != 204 {
		t.Errorf("deleting by hand: %d", st)
	}
}

// A mail about an earlier cancellation does not count for the next one.
func TestCloudDeleteMailsPerCancellation(t *testing.T) {
	e := newCloudTest(t, nil)
	ct, del := e.cancelled(t, "acme", map[string]any{"contactEmail": "chef@acme.example"})
	e.run(del.Add(-7 * cloudDay))
	if up := e.patch(t, ct.TenantId, map[string]any{"state": "active"}); up.ContactEmail != nil {
		t.Errorf("contact of a running subscription: %v", *up.ContactEmail)
	}
	again := del.Add(60 * cloudDay)
	e.patch(t, ct.TenantId, map[string]any{"state": "read_only", "deleteAt": again, "contactEmail": "chef@acme.example"})
	e.mb.refuse("chef@")
	e.run(again.Add(-2 * cloudDay))
	e.run(again)
	if c := e.state(t, ct.TenantId); c.State != store.CloudReadOnly {
		t.Fatal("deleted on the strength of an old mail")
	}
}

func TestCloudContactInvalid(t *testing.T) {
	e := newCloudTest(t, nil)
	ct, _ := e.cancelled(t, "acme", nil)
	if st, code := errCode(t, e.shop, "PATCH", "/cloud/tenants/"+ct.TenantId, map[string]any{"contactEmail": "chef"}); st != 400 || code != "bad_request" {
		t.Errorf("%d %s", st, code)
	}
	if up := e.patch(t, ct.TenantId, map[string]any{"contactEmail": "chef@acme.example"}); up.ContactEmail == nil || *up.ContactEmail != "chef@acme.example" {
		t.Errorf("answer: %v", up.ContactEmail)
	}
	if l := fmt.Sprint(e.audits(t, "cloud.tenant.update")); strings.Contains(l, "chef@") {
		t.Errorf("address in the audit log: %s", l)
	}
}

// Who has no own hosts never reads of servers.
func TestCloudDeleteMailSpeaksOfOwnHostsOnly(t *testing.T) {
	e := newCloudTest(t, nil)
	ct, _ := e.order(t, cloudOrder("acme"))
	texts := func() string {
		c := e.state(t, ct.TenantId)
		var b strings.Builder
		for _, lang := range []string{"de", "en"} {
			for _, admin := range []bool{true, false} {
				b.WriteString(asJSON(e.h.cloudDeleteMail(t.Context(), c, cloudPerson{lang: lang, admin: admin}, cloudStageEarly, time.Now())))
			}
		}
		return strings.ToLower(b.String())
	}
	if s := texts(); strings.Contains(s, "server") {
		t.Errorf("without own hosts: %s", s)
	}
	e.patch(t, ct.TenantId, map[string]any{"plan": "team"})
	jana := e.signIn(t, "it@acme.example")
	id, code, er := e.host(t, jana, "keller")
	if code != 201 {
		t.Fatalf("host: %d %+v", code, er)
	}
	if _, err := e.enroll(t, jana, id); err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(texts(), "server"); n != 4 {
		t.Errorf("with an own host: %d of 4 mails name it", n)
	}
}
