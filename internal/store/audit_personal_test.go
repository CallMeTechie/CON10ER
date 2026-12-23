package store

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestMaskText(t *testing.T) {
	for in, want := range map[string]string{
		"": "", "marc": "ma***", "Jo": "J***", "Örs": "Ö***", "marc.b@gmail.example.de": "m***@g***.de",
		"assistant:marc": "assistant:ma***", "job:marc@x.de": "job:m***@x***.de", "anna für bert": "an*** für be***",
		"Hersteller-Support (Marc Backes)": "Hersteller-Support (Ma***)", "203.0.113.7": "203.0.***.***", "203.0.113.7:443": "203.0.***.***",
		"2001:db8:12:34::1": "2001:db8:***", "::ffff:203.0.113.7": "203.0.***.***", "::1": "0:0:***", "Bei Anna in der Küche": "Be***",
	} {
		if got := MaskText(in); got != want {
			t.Errorf("MaskText(%q) = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string]string{
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/143.0.0.0 Safari/537.36 Edg/143.0": "Edge / Windows",
		"Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605 (KHTML, like Gecko) Version/18.1 Safari/604.1":      "Safari / iOS",
		"Mozilla/5.0 (X11; Linux x86_64; rv:140.0) Gecko/20100101 Firefox/140.0":                                                    "Firefox / Linux",
		"curl/8.5.0": "curl", "anna@example.com": "***",
	} {
		if got := maskUserAgent(in); got != want {
			t.Errorf("maskUserAgent(%q) = %q, want %q", in, got, want)
		}
	}
}

// What goes where, and that nothing is lost.
func TestAuditSplit(t *testing.T) {
	for _, c := range []struct {
		name           string
		e              AuditEvent
		service, cloud bool
		plain          string // name | resource | details that stay
		masked         string // the same, as shown
	}{
		{name: "person on a stack", e: AuditEvent{ActorType: "user", ActorName: "anna", SourceIP: "203.0.113.9", Action: "stack.deploy", ResourceName: "shop", Details: `{"b": 1,"a":2}`},
			plain: `|shop|{"b": 1,"a":2}`, masked: `an***|shop|{"b": 1,"a":2}`},
		{name: "system", e: AuditEvent{ActorType: "system", ActorName: "cloud", Action: "stack.deploy", ResourceName: "shop"},
			plain: `cloud|shop|{}`, masked: `cloud|shop|{}`},
		{name: "service account", e: AuditEvent{ActorType: "service", ActorName: "shop-bot", Action: "stack.deploy", Details: `{"tokenId":"t","tokenName":"CI"}`},
			plain: `shop-bot||{"tokenId":"t","tokenName":"CI"}`, masked: `shop-bot||{"tokenId":"t","tokenName":"CI"}`},
		{name: "assistant of a service account", service: true, e: AuditEvent{ActorType: "assistant", ActorName: "assistant:assistent", Action: "stack.deploy"},
			plain: `assistant:assistent||{}`, masked: `assistant:assistent||{}`},
		{name: "assistant of a person", e: AuditEvent{ActorType: "assistant", ActorName: "assistant:anna", Action: "stack.deploy", Details: `{"approvedBy":["bert"],"approvalId":"x"}`},
			plain: `||{"approvalId":"x"}`, masked: `assistant:an***||{"approvalId":"x","approvedBy":["be***"]}`},
		{name: "plan carried out for a person", e: AuditEvent{ActorType: "assistant", ActorName: "assistant:anna", Action: "stack.deploy", Details: `{"autonomous":true,"onBehalfOf":"anna"}`},
			plain: `||{"autonomous":true}`, masked: `assistant:an***||{"autonomous":true,"onBehalfOf":"an***"}`},
		{name: "job of a person", e: AuditEvent{ActorType: "system", ActorName: "job:anna", Action: "stack.deploy"},
			plain: `||{}`, masked: `job:an***||{}`},
		{name: "failed sign-in", e: AuditEvent{ActorType: "anonymous", Action: "auth.login", ResourceName: "Anna@Example.com", Details: `{"reason":"password"}`},
			plain: `||{"reason":"password"}`, masked: `|A***@E***.com|{"reason":"password"}`},
		{name: "borrowed view", e: AuditEvent{ActorType: "user", ActorName: "op", Action: "stack.stop", Details: `{"viewAs":{"id":"v","for":"anna","forId":"u","operator":"op"}}`},
			plain: `||{"viewAs":{"forId":"u","id":"v"}}`, masked: `o***||{"viewAs":{"for":"an***","forId":"u","id":"v","operator":"o***"}}`},
		{name: "address in an unexpected place", e: AuditEvent{ActorType: "system", ActorName: "system", Action: "stack.deploy", Details: `{"error":"mail to anna@example.com failed","repo":"git@github.com:x/y"}`},
			plain: `system||{"repo":"git@github.com:x/y"}`, masked: `system||{"error":"ma***","repo":"git@github.com:x/y"}`},
		{name: "unknown action", e: AuditEvent{ActorType: "system", ActorName: "system", Action: "new.thing", ResourceName: "x-ray", Details: `{"n":5}`},
			plain: `system||{}`, masked: `system|x-***|{"n":"***"}`},
		{name: "cloud customer", cloud: true, e: AuditEvent{ActorType: "user", ActorName: "anna", Action: "stack.deploy", ResourceName: "mueller-shop", Details: `{"revision":3,"platform":true}`},
			plain: `||{"platform":true}`, masked: `an***|mueller-shop|{"platform":true,"revision":3}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			if c.e.Details == "" {
				c.e.Details = "{}"
			}
			e := c.e
			e.seal(c.service, c.cloud)
			if got := e.plain.actorName + "|" + e.plain.resourceName + "|" + e.plain.details; got != c.plain {
				t.Errorf("stays:  %s\nwant:   %s", got, c.plain)
			}
			if e.plain.sourceIP != "" || e.plain.userAgent != "" {
				t.Error("address or browser stay in the event")
			}
			m, _ := e.Masked()
			if got := m.ActorName + "|" + m.ResourceName + "|" + m.Details; got != c.masked {
				t.Errorf("masked: %s\nwant:   %s", got, c.masked)
			}
			e.restore()
			if e.ActorName != c.e.ActorName || e.ResourceName != c.e.ResourceName || e.SourceIP != c.e.SourceIP {
				t.Errorf("restored: %+v", e)
			}
			got, _ := decodeDetails(e.Details)
			want, _ := decodeDetails(c.e.Details)
			if encodeDetails(got) != encodeDetails(want) {
				t.Errorf("restored details %s, want %s", e.Details, c.e.Details)
			}
		})
	}
}

func mustAppend(t *testing.T, db *DB, e AuditEvent) AuditEvent {
	t.Helper()
	if e.ID == "" {
		e.ID = strconv.FormatInt(time.Now().UnixNano(), 36) + e.Action
	}
	if e.At.IsZero() {
		e.At = time.Now()
	}
	if e.Outcome == "" {
		e.Outcome = "success"
	}
	e, err := db.AppendAudit(context.Background(), e)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func wantVerify(t *testing.T, db *DB, what string, ok bool, check func(AuditVerification) bool) {
	t.Helper()
	v, err := db.VerifyAudit(context.Background())
	if err != nil || v.OK != ok || check != nil && !check(v) {
		t.Fatalf("%s: verify = %+v, %v", what, v, err)
	}
}

const (
	annaID = "aaaaaaaa-0000-4000-8000-000000000001"
	bertID = "bbbbbbbb-0000-4000-8000-000000000002"
)

func auditUser(t *testing.T, db *DB, id, name, tenant string) {
	t.Helper()
	if err := db.CreateUser(WithTenant(context.Background(), tenant), User{ID: id, Username: name, PasswordHash: "x", Kind: UserKindUser, TenantID: tenant,
		CreatedAt: time.Now(), UpdatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
}

// databaseFiles returns everything SQLite has on disk for db.
func databaseFiles(t *testing.T, db *DB) []byte {
	t.Helper()
	var n int
	var name, file string
	if err := db.QueryRowContext(context.Background(), `PRAGMA database_list`).Scan(&n, &name, &file); err != nil {
		t.Fatal(err)
	}
	list, _ := filepath.Glob(file + "*")
	var all []byte
	for _, f := range list {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, b...)
	}
	return all
}

func isSQLite(db *DB) bool { return db.Driver == "sqlite" }

// Deleting a user's data takes text and salt, and nothing else.
func TestEraseAuditUser(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		auditUser(t, db, annaID, "annamaria", DefaultTenantID)
		auditUser(t, db, bertID, "bertram", DefaultTenantID)
		own := mustAppend(t, db, AuditEvent{ActorType: "user", ActorID: annaID, ActorName: "annamaria", SourceIP: "203.0.113.77", Action: "stack.deploy", ResourceName: "shop"})
		by := mustAppend(t, db, AuditEvent{ActorType: "user", ActorID: bertID, ActorName: "bertram", Action: "user.create", ResourceType: "user", ResourceID: annaID, ResourceName: "annamaria"})
		failed := mustAppend(t, db, AuditEvent{ActorType: "anonymous", SourceIP: "198.51.100.77", Action: "auth.login", ResourceName: "Annamaria", Outcome: "failure"})
		other := mustAppend(t, db, AuditEvent{ActorType: "anonymous", SourceIP: "198.51.100.78", Action: "auth.login", ResourceName: "annamaria2", Outcome: "failure"})
		plan := mustAppend(t, db, AuditEvent{ActorType: "system", ActorName: "approvals", Action: "approval.execute", Details: `{"autonomous":true,"onBehalfOf":"annamaria"}`})
		for i := range 300 { // enough for page splits
			mustAppend(t, db, AuditEvent{ID: fmt.Sprint("fill", i), ActorType: "user", ActorID: annaID, ActorName: "annamaria", Action: "container.stop", UserAgent: strings.Repeat("ua", i%90)})
		}
		if _, err := db.EraseAuditUser(ctx, annaID); !errors.Is(err, ErrUserExists) {
			t.Fatalf("existing user: %v", err)
		}
		if _, err := db.ExecContext(ctx, db.q(`DELETE FROM users WHERE id = ?`), annaID); err != nil {
			t.Fatal(err)
		}
		people, err := db.ListAuditPeople(ctx)
		if err != nil || len(people) != 1 || people[0].ID != annaID || people[0].Name != "annamaria" || people[0].Events != 302 {
			t.Fatalf("people: %+v %v", people, err)
		}
		if n, err := db.EraseAuditUser(WithTenant(ctx, "another"), annaID); !errors.Is(err, ErrNotFound) {
			t.Fatalf("from another tenant: %d %v", n, err)
		}
		if _, err := db.EraseAuditUser(ctx, annaID); err != nil {
			t.Fatal(err)
		}
		if _, err := db.EraseAuditUser(ctx, annaID); !errors.Is(err, ErrNotFound) {
			t.Fatalf("second time: %v", err)
		}
		got := map[int64]AuditEvent{}
		list, err := db.ListAudit(ctx, AuditFilter{Limit: 500})
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range list {
			got[e.Seq] = e
		}
		if e := got[own.Seq]; e.ActorName != "" || e.SourceIP != "" || e.ActorID != annaID || e.ResourceName != "shop" || e.Data().Actor != AuditDataDeleted {
			t.Errorf("own event: %+v", e)
		}
		if e := got[by.Seq]; e.ActorName != "bertram" || e.ResourceName != "" || e.Data() != (AuditDataStates{AuditDataShown, AuditDataDeleted}) {
			t.Errorf("event about the user: %+v", e)
		}
		if e := got[plan.Seq]; e.ActorName != "approvals" || e.Details != `{"autonomous":true}` {
			t.Errorf("plan for the user: %+v", e)
		}
		if e := got[failed.Seq]; e.ResourceName != "" || e.SourceIP != "" {
			t.Errorf("failed sign-in: %+v", e)
		}
		if e := got[other.Seq]; e.ResourceName != "annamaria2" || e.SourceIP == "" {
			t.Errorf("someone else: %+v", e)
		}
		wantVerify(t, db, "after erasing", true, func(v AuditVerification) bool { return v.Erased == 304 && v.Checked == 305 })

		if err := db.ScrubDeleted(ctx); err != nil {
			t.Fatal(err)
		}
		if _, err := db.GetSetting(ctx, settingAuditScrub); !errors.Is(err, ErrNotFound) {
			t.Errorf("still due: %v", err)
		}
		if isSQLite(db) {
			raw := databaseFiles(t, db)
			if !bytes.Contains(raw, []byte("bertram")) || !bytes.Contains(raw, []byte("annamaria2")) {
				t.Fatal("the search in the files finds nothing at all")
			}
			raw = bytes.ReplaceAll(raw, []byte("annamaria2"), nil)
			for _, s := range []string{"annamaria", "Annamaria", "203.0.113.77", "198.51.100.77"} {
				if bytes.Contains(raw, []byte(s)) {
					t.Errorf("%q is still in the files of the database", s)
				}
			}
		}
	})
}

func TestAuditPersonalTampering(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		e := mustAppend(t, db, AuditEvent{ActorType: "user", ActorName: "anna", Action: "stack.deploy"})
		plain := mustAppend(t, db, AuditEvent{ActorType: "system", ActorName: "system", Action: "stack.deploy"})
		if _, err := db.ExecContext(ctx, `UPDATE audit_personal SET name = 'mallory'`); err == nil {
			t.Fatal("personal data can be changed")
		}
		if _, err := db.ExecContext(ctx, db.q(insertAuditPart), plain.Seq, 1, 1, "00", "mallory", "{}"); err != nil {
			t.Fatal(err)
		}
		wantVerify(t, db, "planted", false, func(v AuditVerification) bool {
			return v.BrokenAtSeq == plain.Seq && v.Reason == reasonPersonal && !v.Before
		})
		if _, err := db.ExecContext(ctx, `DELETE FROM audit_personal`); err != nil {
			t.Fatal(err)
		}
		wantVerify(t, db, "deleted", true, func(v AuditVerification) bool { return v.Erased == 1 })
		if _, err := db.ExecContext(ctx, db.q(insertAuditPart), e.Seq, 1, e.AtMicros, "00", "mallory", "{}"); err != nil {
			t.Fatal(err)
		}
		wantVerify(t, db, "replaced", false, func(v AuditVerification) bool { return v.BrokenAtSeq == e.Seq })
	})
}

// Without the right to reveal, the filter finds no hidden names.
func TestAuditActorFilter(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		mustAppend(t, db, AuditEvent{ActorType: "user", ActorID: annaID, ActorName: "anna", Action: "a.b"})
		mustAppend(t, db, AuditEvent{ActorType: "user", ActorID: bertID, ActorName: "bert", Action: "a.b"})
		mustAppend(t, db, AuditEvent{ActorType: "system", ActorName: "system", Action: "a.b"})
		for _, c := range []struct {
			f    AuditFilter
			want int
		}{
			{AuditFilter{Actor: "anna"}, 1}, {AuditFilter{Actor: "anna", ActorPlainOnly: true}, 0},
			{AuditFilter{Actor: "anna", ActorPlainOnly: true, ActorSelf: annaID, ActorSelfName: "anna"}, 1},
			{AuditFilter{Actor: "bert", ActorPlainOnly: true, ActorSelf: annaID, ActorSelfName: "anna"}, 0},
			{AuditFilter{Actor: "system", ActorPlainOnly: true}, 1}, {AuditFilter{ActorID: bertID}, 1}, {AuditFilter{Seqs: []int64{}}, 0},
			{AuditFilter{Seqs: []int64{1, 3, 99}}, 2},
		} {
			if got, err := db.ListAudit(context.Background(), c.f); err != nil || len(got) != c.want {
				t.Errorf("%+v: %d events, %v, want %d", c.f, len(got), err, c.want)
			}
		}
	})
}

func TestExpireAuditPersonal(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		now := time.Now()
		mustAppend(t, db, AuditEvent{ActorType: "user", ActorName: "anna", Action: "user.update", ResourceName: "bert", At: now.AddDate(0, 0, -31)})
		mustAppend(t, db, AuditEvent{ActorType: "user", ActorName: "anna", Action: "user.update", ResourceName: "bert", At: now.AddDate(0, 0, -29)})
		if n, err := db.ExpireAuditPersonal(ctx, now.AddDate(0, 0, -30)); err != nil || n != 2 {
			t.Fatalf("expired %d, %v", n, err)
		}
		wantVerify(t, db, "expired", true, func(v AuditVerification) bool { return v.Erased == 1 })
		// The time limit alone rewrites the database at most weekly.
		if err := db.SetSetting(ctx, settingAuditScrubAt, now.Add(-time.Hour).UTC().Format(time.RFC3339)); err != nil {
			t.Fatal(err)
		}
		if err := db.ScrubDeleted(ctx); err != nil {
			t.Fatal(err)
		}
		if v, _ := db.GetSetting(ctx, settingAuditScrub); v != scrubWeekly {
			t.Errorf("scrub due: %q", v)
		}
	})
}

func TestPurgeAuditPersonal(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		const cust = "cccccccc-0000-4000-8000-000000000003"
		if err := db.CreateTenant(ctx, Tenant{ID: cust, Name: "Müller GmbH", Slug: "mueller", Kind: TenantKindCloud, CreatedAt: time.Now(), UpdatedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
		if err := db.CreateCloudTenant(ctx, CloudTenant{TenantID: cust, Slug: "mueller", Name: "Müller GmbH", ExternalRef: "r1", State: CloudActive,
			AdminEmail: "eva@mueller.example", CreatedAt: time.Now(), UpdatedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
		auditUser(t, db, bertID, "bertram", DefaultTenantID)
		auditUser(t, db, annaID, "eva@mueller.example", cust)
		mustAppend(t, db, AuditEvent{ActorType: "user", ActorID: bertID, ActorName: "bertram", Action: "cloud.tenant.create", ResourceType: "tenant", ResourceID: cust,
			ResourceName: "Müller GmbH", Details: `{"admin":"eva@mueller.example"}`, TenantID: DefaultTenantID})
		mustAppend(t, db, AuditEvent{ActorType: "user", ActorID: annaID, ActorName: "eva@mueller.example", SourceIP: "203.0.113.77", Action: "stack.deploy",
			ResourceName: "mueller-shop", Details: `{"file":"mueller.yml"}`, TenantID: cust})
		mustAppend(t, db, AuditEvent{ActorType: "user", ActorID: bertID, ActorName: "bertram", Action: "stack.stop", ResourceName: "mueller-shop", TenantID: cust})
		mustAppend(t, db, AuditEvent{ActorType: "anonymous", SourceIP: "203.0.113.78", Action: "auth.login", ResourceName: "EVA@mueller.example", TenantID: DefaultTenantID})
		mustAppend(t, db, AuditEvent{ActorType: "anonymous", SourceIP: "203.0.113.79", Action: "auth.login", ResourceName: "geneva@mueller.example", TenantID: DefaultTenantID})
		if err := db.PurgeTenant(ctx, cust, time.Now()); err != nil {
			t.Fatal(err)
		}
		if err := db.ScrubDeleted(ctx); err != nil {
			t.Fatal(err)
		}
		list, err := db.ListAudit(ctx, AuditFilter{})
		if err != nil || len(list) != 5 {
			t.Fatalf("%d events, %v", len(list), err)
		}
		slices.Reverse(list)
		var got []string
		for _, e := range list {
			got = append(got, e.ActorName+"|"+e.SourceIP+"|"+e.ResourceName+"|"+e.Details)
		}
		want := []string{"bertram|||{}", "|||{}", "bertram|||{}", "|||{}", "|203.0.113.79|geneva@mueller.example|{}"}
		if !slices.Equal(got, want) {
			t.Errorf("left:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
		wantVerify(t, db, "after the purge", true, func(v AuditVerification) bool { return v.Erased == 4 })
		if isSQLite(db) {
			raw := bytes.ReplaceAll(databaseFiles(t, db), []byte("geneva@mueller.example"), nil)
			for _, s := range []string{"eva@mueller", "Müller", "mueller-shop", "mueller.yml", "203.0.113.77", "203.0.113.78"} {
				if i := bytes.Index(bytes.ToLower(raw), bytes.ToLower([]byte(s))); i >= 0 {
					t.Errorf("%q is still in the files: %q", s, raw[max(0, i-80):i+80])
				}
			}
		}
	})
}

// ---- the old chain ----

// legacyLog takes the database back to before the migration and writes a
// log like an older release did.
func legacyLog(t testing.TB, db *DB, events []AuditEvent, tamper func(i int, e *AuditEvent)) (up func()) {
	t.Helper()
	ctx := context.Background()
	p, err := db.migrationProvider()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.DownTo(ctx, 81); err != nil {
		t.Fatal(err)
	}
	if err := db.InTx(ctx, func(tx *sql.Tx) error {
		st, err := tx.PrepareContext(ctx, db.q(`INSERT INTO audit_events (id, at, actor_type, actor_id, actor_name, source_ip, user_agent, action, resource_type,
			resource_id, resource_name, environment_id, outcome, details, request_id, prev_hash, hash, tenant_id)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`))
		if err != nil {
			return err
		}
		defer func() { _ = st.Close() }()
		prev := GenesisHash
		for i := range events {
			e := &events[i]
			if e.Details == "" {
				e.Details = "{}"
			}
			if e.TenantID == "" {
				e.TenantID = DefaultTenantID
			}
			e.ID, e.AtMicros, e.PrevHash, e.Outcome = fmt.Sprint("old-", i), micros(time.Now()), prev, "success"
			e.Hash = e.legacyHash()
			prev = e.Hash
			if tamper != nil {
				tamper(i, e)
			}
			if _, err := st.ExecContext(ctx, e.ID, e.AtMicros, e.ActorType, e.ActorID, e.ActorName, e.SourceIP, e.UserAgent, e.Action, e.ResourceType,
				e.ResourceID, e.ResourceName, e.EnvironmentID, e.Outcome, e.Details, e.RequestID, e.PrevHash, e.Hash, e.TenantID); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return func() {
		if _, err := p.Up(ctx); err != nil {
			t.Fatal(err)
		}
	}
}

func oldEvents(n int) []AuditEvent {
	out := make([]AuditEvent, n)
	for i := range out {
		switch i % 4 {
		case 0:
			out[i] = AuditEvent{ActorType: "user", ActorID: annaID, ActorName: "annamaria", SourceIP: "203.0.113.77", UserAgent: "Mozilla/5.0 (X11; Linux x86_64) Firefox/140.0",
				Action: "stack.deploy", ResourceType: "stack", ResourceID: "s1", ResourceName: "shop", Details: `{"revision":` + strconv.Itoa(i) + `}`}
		case 1:
			out[i] = AuditEvent{ActorType: "anonymous", SourceIP: "198.51.100.77", Action: "auth.login", ResourceType: "user", ResourceName: "annamaria", Details: `{"reason":"password"}`}
		case 2:
			out[i] = AuditEvent{ActorType: "system", ActorName: "system", Action: "container.stop", ResourceName: "web"}
		default:
			out[i] = AuditEvent{ActorType: "user", ActorID: bertID, ActorName: "bertram", SourceIP: "203.0.113.78", Action: "user.update", ResourceType: "user", ResourceID: annaID,
				ResourceName: "annamaria", Details: `{"email":"annamaria@example.com","role":"viewer"}`}
		}
	}
	return out
}

func TestConvertAudit(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		auditUser(t, db, bertID, "bertram", DefaultTenantID)
		const n = 3*auditConvertBatch + 7
		legacyLog(t, db, oldEvents(n), nil)()
		before, err := db.ListAudit(ctx, AuditFilter{Limit: 500})
		if err != nil || len(before) == 0 || before[2].Data().Actor != AuditDataShown {
			t.Fatalf("list before: %d %v", len(before), err)
		}
		if m, _ := before[1].Masked(); strings.Contains(m.ActorName+m.ResourceName+m.Details, "annamaria") {
			t.Errorf("an old entry is shown in full: %+v", m)
		}
		if got, _ := db.ListAudit(ctx, AuditFilter{Actor: "annamaria", ActorPlainOnly: true}); len(got) != 0 {
			t.Error("the filter finds hidden names in old entries")
		}
		wantVerify(t, db, "before", true, func(v AuditVerification) bool { return v.Converting && v.Checked == n })

		// The server works while it converts, and stops in the middle.
		in, err := db.loadConvertInfo(ctx)
		if err != nil {
			t.Fatal(err)
		}
		mustAppend(t, db, AuditEvent{ID: "new-1", ActorType: "user", ActorID: annaID, ActorName: "annamaria", Action: "stack.deploy"})
		wantVerify(t, db, "with the anchor", true, func(v AuditVerification) bool { return v.Converting && v.Checked == n+2 })
		if done, err := db.convertAuditBatch(ctx, in); err != nil || done {
			t.Fatalf("first batch: %v %v", done, err)
		}
		mustAppend(t, db, AuditEvent{ID: "new-2", ActorType: "user", ActorID: bertID, ActorName: "bertram", Action: "stack.deploy"})
		wantVerify(t, db, "in the middle", true, func(v AuditVerification) bool { return v.Converting && v.Checked == n+3 })
		stopped, cancel := context.WithCancel(ctx)
		cancel()
		if err := db.ConvertAudit(stopped, true); err == nil {
			t.Fatal("a cancelled conversion reported success")
		}
		wantVerify(t, db, "after the interruption", true, nil)
		if err := db.ConvertAudit(ctx, true); err != nil {
			t.Fatal(err)
		}
		wantVerify(t, db, "converted", true, func(v AuditVerification) bool { return !v.Converting && v.Checked == n+4 && v.Erased == 0 })
		if err := db.ConvertAudit(ctx, false); err != nil {
			t.Fatal(err)
		}
		wantVerify(t, db, "twice", true, func(v AuditVerification) bool { return v.Checked == n+4 })

		after, err := db.ListAudit(ctx, AuditFilter{Limit: 500, BeforeSeq: before[0].Seq + 1})
		if err != nil || len(after) != len(before) {
			t.Fatal(len(after), err)
		}
		for i := range after {
			a, b := after[i], before[i]
			if a.ID != b.ID || a.ActorName != b.ActorName || a.SourceIP != b.SourceIP || a.UserAgent != b.UserAgent || a.ResourceName != b.ResourceName {
				t.Fatalf("changed: %+v\nwas: %+v", a, b)
			}
			x, _ := decodeDetails(a.Details)
			y, _ := decodeDetails(b.Details)
			if encodeDetails(x) != encodeDetails(y) {
				t.Fatalf("details %s, were %s", a.Details, b.Details)
			}
		}
		var left int
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_events WHERE actor_name LIKE '%annamaria%' OR resource_name LIKE '%annamaria%'
			OR details LIKE '%annamaria%' OR source_ip <> '' OR user_agent <> ''`).Scan(&left); err != nil || left != 0 {
			t.Fatalf("%d entries still hold names: %v", left, err)
		}
		if _, err := db.ExecContext(ctx, `UPDATE audit_events SET hash = 'x' WHERE seq = 1`); err == nil {
			t.Error("a converted entry can be changed")
		}

		// The converted entries can lose their names, also in the files.
		if _, err := db.EraseAuditUser(ctx, annaID); err != nil {
			t.Fatal(err)
		}
		if err := db.ScrubDeleted(ctx); err != nil {
			t.Fatal(err)
		}
		wantVerify(t, db, "erased", true, func(v AuditVerification) bool { return v.Erased > n/2 })
		if isSQLite(db) {
			raw := databaseFiles(t, db)
			for _, s := range []string{"annamaria", "203.0.113.77", "198.51.100.77"} {
				if bytes.Contains(raw, []byte(s)) {
					t.Errorf("%q is still in the files of the database", s)
				}
			}
		}
	})
}

// A log that was damaged before stays reported as damaged for good.
func TestConvertDamagedAudit(t *testing.T) {
	for name, tamper := range map[string]func(int, *AuditEvent){
		"content": func(i int, e *AuditEvent) {
			if i == 600 {
				e.ActorName = "mallory"
			}
		},
		"link": func(i int, e *AuditEvent) {
			if i == 600 {
				e.PrevHash = strings.Repeat("f", 64)
				e.Hash = e.legacyHash()
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			eachDB(t, func(t *testing.T, db *DB) {
				ctx := context.Background()
				legacyLog(t, db, oldEvents(1200), tamper)()
				broken := func(v AuditVerification) bool { return v.Before && v.BrokenAtSeq == 601 && v.Reason != "" }
				wantVerify(t, db, "before", false, broken)
				if err := db.ConvertAudit(ctx, false); err != nil {
					t.Fatal(err)
				}
				wantVerify(t, db, "converted", false, broken)
				mustAppend(t, db, AuditEvent{ActorType: "system", ActorName: "system", Action: "stack.deploy"})
				wantVerify(t, db, "later", false, broken)
				// The working table is not what counts.
				if _, err := db.ExecContext(ctx, `UPDATE audit_conversion SET broken_seq = 0, broken_reason = ''`); err != nil {
					t.Fatal(err)
				}
				wantVerify(t, db, "with a forged state", false, broken)
				list, _ := db.ListAudit(ctx, AuditFilter{ActionPrefix: "audit.convert"})
				if len(list) != 1 || !strings.Contains(list[0].Details, `"brokenAtSeq":601`) || !strings.Contains(list[0].Details, `"legacyHash":"`) {
					t.Errorf("result entry: %+v", list)
				}
			})
		})
	}
}

// Customers deleted before the update leave no names behind either.
func TestConvertDeletedCustomer(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		const cust = "cccccccc-0000-4000-8000-000000000003"
		auditUser(t, db, bertID, "bertram", DefaultTenantID)
		if err := db.CreateTenant(ctx, Tenant{ID: cust, Name: "x", Slug: "x", Kind: TenantKindCloud, CreatedAt: time.Now(), UpdatedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
		if err := db.CreateCloudTenant(ctx, CloudTenant{TenantID: cust, Slug: "x", Name: "x", ExternalRef: "r", State: CloudActive, CreatedAt: time.Now(), UpdatedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
		if err := db.PurgeTenant(ctx, cust, time.Now()); err != nil {
			t.Fatal(err)
		}
		legacyLog(t, db, []AuditEvent{
			{ActorType: "user", ActorID: bertID, ActorName: "bertram", Action: "cloud.tenant.create", ResourceType: "tenant", ResourceID: cust, ResourceName: "Müller GmbH",
				Details: `{"admin":"eva@mueller.example"}`},
			{ActorType: "user", ActorID: annaID, ActorName: "eva@mueller.example", SourceIP: "203.0.113.77", Action: "stack.deploy", ResourceName: "mueller-shop", TenantID: cust},
			{ActorType: "anonymous", SourceIP: "203.0.113.78", Action: "auth.login", ResourceName: "eva@mueller.example"},
			{ActorType: "user", ActorID: bertID, ActorName: "bertram", Action: "stack.stop", ResourceName: "shop"},
		}, nil)()
		if err := db.ConvertAudit(ctx, false); err != nil {
			t.Fatal(err)
		}
		wantVerify(t, db, "converted", true, nil)
		list, _ := db.ListAudit(ctx, AuditFilter{BeforeSeq: 5})
		all := fmt.Sprint(list)
		if strings.Contains(strings.ToLower(all), "mueller") || strings.Contains(all, "Müller") || strings.Contains(all, "203.0.113.7") {
			t.Errorf("names of the deleted customer: %s", all)
		}
		if list[3].ActorName != "bertram" || list[0].ActorName != "bertram" {
			t.Errorf("the operator's name is gone: %+v", list)
		}
	})
}

// The size of a large installation; run it with CON10ER_TEST_AUDIT_EVENTS=1000000.
func TestConvertLargeAudit(t *testing.T) {
	n, _ := strconv.Atoi(os.Getenv("CON10ER_TEST_AUDIT_EVENTS"))
	if n == 0 {
		t.Skip("CON10ER_TEST_AUDIT_EVENTS is not set")
	}
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		up := legacyLog(t, db, oldEvents(n), nil)
		step := func(what string, fn func() error) {
			start := time.Now()
			if err := fn(); err != nil {
				t.Fatalf("%s: %v", what, err)
			}
			t.Logf("%-28s %v", what, time.Since(start).Round(time.Millisecond))
		}
		step("migration", func() error { up(); return nil })
		runtime.GC()
		stop, peak, slowest := make(chan struct{}), uint64(0), time.Duration(0)
		finished := make(chan struct{})
		go func() { // the server keeps writing meanwhile
			defer close(finished)
			for i := 0; ; i++ {
				select {
				case <-stop:
					return
				case <-time.After(50 * time.Millisecond):
				}
				start := time.Now()
				if _, err := db.AppendAudit(ctx, AuditEvent{ID: fmt.Sprint("live-", i), At: start, ActorType: "user", ActorName: "live", Action: "x", Outcome: "success"}); err != nil {
					t.Error(err)
				}
				slowest = max(slowest, time.Since(start))
				var m runtime.MemStats
				runtime.ReadMemStats(&m)
				peak = max(peak, m.HeapAlloc)
			}
		}()
		step("conversion", func() error { return db.ConvertAudit(ctx, true) })
		close(stop)
		<-finished
		t.Logf("slowest write meanwhile %v, heap at most %d MB", slowest.Round(time.Millisecond), peak>>20)
		step("rewriting the file", func() error { return db.ScrubDeleted(ctx) })
		step("check of the chain", func() error {
			v, err := db.VerifyAudit(ctx)
			if !v.OK {
				t.Errorf("%+v", v)
			}
			return err
		})
	})
}
