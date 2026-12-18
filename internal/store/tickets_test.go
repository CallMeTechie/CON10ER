package store

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"
)

// TestTickets: numbers count up, the thread keeps its order, files purge
// their content, escalations round-trip and old requests go with everything.
func TestTickets(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		now := time.Now().UTC().Truncate(time.Microsecond)
		mk := func(id string, at time.Time) int64 {
			tk := Ticket{ID: id, TenantID: "t1", RequesterID: "u1", RequesterName: "Lena", Subject: "Backups " + id, Topic: "backups",
				Urgency: "normal", Refs: "[]", Context: "{}", Level: TicketLevelTenant, Status: TicketNew, CreatedAt: at, UpdatedAt: at}
			n, err := db.CreateTicket(ctx, tk, TicketMessage{ID: id + "-m1", TicketID: id, Kind: MsgMessage, Level: TicketLevelUser,
				Audience: AudienceAll, AuthorID: "u1", AuthorName: "Lena", Body: "Hallo", CreatedAt: at})
			if err != nil {
				t.Fatal(err)
			}
			return n
		}
		if a, b := mk("a", now), mk("b", now.Add(-3*365*24*time.Hour)); a != 1 || b != 2 {
			t.Fatalf("numbers %d %d", a, b)
		}
		if err := db.AddTicketMessage(ctx, TicketMessage{ID: "a-m2", TicketID: "a", Kind: MsgNote, Level: TicketLevelTenant,
			Audience: AudienceLevel, AuthorName: "Tom", Body: "intern", CreatedAt: now.Add(time.Minute)}); err != nil {
			t.Fatal(err)
		}
		if err := db.SetTicketMessageAudience(ctx, "a-m2", AudienceUp); err != nil {
			t.Fatal(err)
		}
		msgs, err := db.TicketMessages(ctx, "a")
		if err != nil || len(msgs) != 2 || msgs[1].Audience != AudienceUp || msgs[1].Data != "{}" {
			t.Fatalf("messages %+v %v", msgs, err)
		}
		if err := db.UpdateTicketState(ctx, "a", TicketLevelProvider, TicketDone, now); err != nil {
			t.Fatal(err)
		}
		got, err := db.GetTicket(ctx, "1")
		if err != nil || got.Level != TicketLevelProvider || got.ClosedAt == nil {
			t.Fatalf("by number %+v %v", got, err)
		}
		f := TicketFile{ID: "f1", TicketID: "a", MessageID: "a-m1", Kind: TicketFileUpload, Name: "x.png", Size: 3, Data: []byte{1, 2, 3},
			CreatedAt: now.Add(-100 * 24 * time.Hour)}
		if err := db.AddTicketFile(ctx, f); err != nil {
			t.Fatal(err)
		}
		if g, err := db.GetTicketFile(ctx, "f1"); err != nil || !bytes.Equal(g.Data, []byte{1, 2, 3}) {
			t.Fatalf("file %+v %v", g, err)
		}
		if n, err := db.PurgeTicketFiles(ctx, TicketFileUpload, now.Add(-90*24*time.Hour), now); err != nil || n != 1 {
			t.Fatalf("purge %d %v", n, err)
		}
		if g, _ := db.GetTicketFile(ctx, "f1"); g.Data != nil || g.PurgedAt == nil {
			t.Fatalf("purged %+v", g)
		}
		e := Escalation{TicketID: "a", State: EscalationSent, IdemKey: "inst-1-abc", VendorID: 1046, VendorNumber: "#1046",
			Priority: "high", Cursor: "3051", EscalatedBy: "u9", EscalatedAt: now, NextAt: now.Add(time.Minute)}
		if err := db.SaveEscalation(ctx, e); err != nil {
			t.Fatal(err)
		}
		e.Cursor = "3060"
		if err := db.SaveEscalation(ctx, e); err != nil {
			t.Fatal(err)
		}
		if g, err := db.GetEscalation(ctx, "a"); err != nil || g.Cursor != "3060" || g.VendorID != 1046 {
			t.Fatalf("escalation %+v %v", g, err)
		}
		gone, err := db.DeleteOldTickets(ctx, now.Add(-2*365*24*time.Hour))
		if err != nil || len(gone) != 1 || gone[0] != 2 {
			t.Fatalf("delete %v %v", gone, err)
		}
		if _, err := db.GetTicket(ctx, "b"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("old ticket: %v", err)
		}
	})
}
