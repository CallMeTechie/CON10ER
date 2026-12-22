package server

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/store"
	"github.com/callmetechie/con10er/internal/supportlink"
)

// breakEnd makes the database refuse to end rows of a table; the returned
// function repairs it.
func (f *remoteFixture) breakEnd(t *testing.T, table string) func() {
	t.Helper()
	ctx := context.Background()
	create, drop := `CREATE TRIGGER no_end_`+table+` BEFORE UPDATE OF ended_at ON `+table+`
		BEGIN SELECT RAISE(ABORT, 'forced error'); END`, `DROP TRIGGER no_end_`+table
	if onPostgres(f.e.db) {
		create, drop = `CREATE FUNCTION no_end_`+table+`() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'forced error'; END $$;
			CREATE TRIGGER no_end_`+table+` BEFORE UPDATE OF ended_at ON `+table+` FOR EACH ROW EXECUTE FUNCTION no_end_`+table+`()`,
			`DROP FUNCTION no_end_`+table+` CASCADE`
	}
	if _, err := f.e.db.ExecContext(ctx, create); err != nil {
		t.Fatal(err)
	}
	return func() {
		t.Helper()
		if _, err := f.e.db.ExecContext(ctx, drop); err != nil {
			t.Fatal(err)
		}
	}
}

// closed checks that the vendor is out and that nothing connects the grant again.
func (f *remoteFixture) closed(t *testing.T, id string, v *vendor, vl *vendorLink) {
	t.Helper()
	h := f.e.h
	// The installation itself, past the relay, for a request that already had the session.
	req := httptest.NewRequest("GET", "http://"+vl.host+"/api/v1/auth/me", nil).WithContext(context.WithValue(context.Background(), ctxVendorKey{}, vl))
	rec := httptest.NewRecorder()
	h.root.ServeHTTP(rec, req)
	if rec.Code != 401 {
		t.Fatalf("installation: %d", rec.Code)
	}
	v.gone()
	waitUntil(t, "relay to drop the installation", func() bool { return f.relay.Stats().Installations == 0 && h.remoteConn(id) == nil })
	for range 3 {
		h.sweepGrants(context.Background(), true)
		if h.remoteConn(id) != nil {
			t.Fatal("the grant connects again")
		}
	}
}

func (f *remoteFixture) connected(t *testing.T) (api.RemoteSupportGrant, *vendor, *vendorLink) {
	t.Helper()
	g := f.grant(t, api.RemoteSupportGrantRequestModeRead, f.a.Id)
	v, code, body := f.connect(t, f.token(t, func(c *supportlink.Claims) { c.Code = *g.Code }))
	if v == nil {
		t.Fatalf("connect: %d %s", code, body)
	}
	c := f.e.h.remoteConn(g.Id)
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, vl := range c.vendors {
		return g, v, vl
	}
	t.Fatal("no session")
	return g, v, nil
}

func (f *remoteFixture) stored(t *testing.T, id string) store.SupportGrant {
	t.Helper()
	g, err := f.e.db.GetSupportGrant(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

// TestRemoteSupportEndFails: the database does not store the end. The support
// is out all the same, the customer learns of it, nothing connects again, not
// even after a restart, and the second try works.
func TestRemoteSupportEndFails(t *testing.T) {
	for _, restart := range []bool{false, true} {
		dir := t.TempDir()
		f := newRemoteFixture(t, func(o *Options) { o.DataDir = dir })
		g, v, vl := f.connected(t)
		path := "/remote-support/grants/" + g.Id
		repair := f.breakEnd(t, "support_grants")
		if st, code := errCode(t, f.admin, "DELETE", path, nil); st != 503 || code != "remote_end_failed" {
			t.Fatalf("end: %d %s", st, code)
		}
		f.closed(t, g.Id, v, vl)
		if s := f.state(t); len(s.Active) != 1 || s.Active[0].EndUnsaved == nil || s.Active[0].Status != api.RemoteSupportGrantStatusError {
			t.Fatalf("state: %+v", s.Active)
		}
		if f.stored(t, g.Id).EndedAt != nil {
			t.Fatal("the database stored the end")
		}
		marker := filepath.Join(dir, "remote-support-ended", g.Id)
		if _, err := os.Stat(marker); err != nil {
			t.Fatal(err)
		}
		if restart {
			// Nothing in memory: only the file knows that the grant ended.
			f.e.h.startRemoteSupport()
			f.closed(t, g.Id, v, vl)
		}
		if st, code := errCode(t, f.admin, "DELETE", path, nil); st != 503 || code != "remote_end_failed" {
			t.Fatalf("second try with the error: %d %s", st, code)
		}
		repair()
		if restart {
			f.e.h.startRemoteSupport()
			f.e.h.sweepGrants(context.Background(), true) // the loop, with who and why from the file
		} else if code := f.admin.do("DELETE", path, nil, nil); code != 204 {
			t.Fatalf("second try: %d", code)
		}
		if gr := f.stored(t, g.Id); gr.EndedAt == nil || gr.EndReason != "revoked" || gr.EndedBy == "" || gr.EndedBy == "system" {
			t.Fatalf("grant: %+v", gr)
		}
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Fatalf("marker: %v", err)
		}
		if len(f.e.h.unsavedEnds()) != 0 || f.e.h.remoteConn(g.Id) != nil {
			t.Fatal("something is left")
		}
		if code := f.admin.do("DELETE", path, nil, nil); code != 204 {
			t.Fatalf("ending an ended grant: %d", code)
		}
		f.grant(t, api.RemoteSupportGrantRequestModeRead, f.a.Id) // a new one is possible
	}
}

// TestRemoteSupportEndViewFails: the grant ends, but not the view of the support person.
func TestRemoteSupportEndViewFails(t *testing.T) {
	f := newRemoteFixture(t)
	g, v, vl := f.connected(t)
	repair := f.breakEnd(t, "view_sessions")
	if st, code := errCode(t, f.admin, "DELETE", "/remote-support/grants/"+g.Id, nil); st != 503 || code != "remote_end_failed" {
		t.Fatalf("end: %d %s", st, code)
	}
	f.closed(t, g.Id, v, vl)
	repair()
	if code := f.admin.do("DELETE", "/remote-support/grants/"+g.Id, nil, nil); code != 204 {
		t.Fatalf("second try: %d", code)
	}
	if s, err := f.e.db.GetViewSession(context.Background(), vl.viewID); err != nil || s.EndedAt == nil {
		t.Fatalf("view: %+v %v", s, err)
	}
}

// TestRemoteSupportEndRetries: the end of the time and switching Fernsupport
// off are stored by themselves once the database works again.
func TestRemoteSupportEndRetries(t *testing.T) {
	ctx := context.Background()
	t.Run("expired", func(t *testing.T) {
		f := newRemoteFixture(t)
		now := time.Now().UTC()
		g := store.SupportGrant{ID: "short", TenantIDs: []string{f.a.Id}, Mode: "read", Minutes: 60, CreatedBy: "x", CreatedAt: now,
			ExpiresAt: now.Add(500 * time.Millisecond)}
		if err := f.e.db.CreateSupportGrant(ctx, g); err != nil {
			t.Fatal(err)
		}
		repair := f.breakEnd(t, "support_grants")
		f.e.h.connectGrant(g)
		waitUntil(t, "the end of the time", func() bool { return len(f.e.h.unsavedEnds()) == 1 })
		waitUntil(t, "the connection to close", func() bool { return f.relay.Stats().Installations == 0 })
		repair()
		f.e.h.sweepGrants(ctx, true)
		if gr := f.stored(t, g.ID); gr.EndedAt == nil || gr.EndReason != "expired" || gr.EndedBy != "system" {
			t.Fatalf("grant: %+v", gr)
		}
	})
	t.Run("disabled", func(t *testing.T) {
		f := newRemoteFixture(t)
		g, v, vl := f.connected(t)
		repair := f.breakEnd(t, "support_grants")
		rules := f.e.h.supportRules(ctx)
		rules.VendorEnabled = false
		if code := f.admin.do("PUT", "/support-access", rules, nil); code != 200 {
			t.Fatalf("rules: %d", code)
		}
		f.closed(t, g.Id, v, vl)
		// Switched on again before the end is stored: the old grant stays closed.
		rules.VendorEnabled = true
		if code := f.admin.do("PUT", "/support-access", rules, nil); code != 200 {
			t.Fatalf("rules: %d", code)
		}
		f.closed(t, g.Id, v, vl)
		repair()
		f.e.h.sweepGrants(ctx, true)
		if gr := f.stored(t, g.Id); gr.EndedAt == nil || gr.EndReason != "disabled" || f.e.h.remoteConn(g.Id) != nil {
			t.Fatalf("grant: %+v", gr)
		}
	})
}
