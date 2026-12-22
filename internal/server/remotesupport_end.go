package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/callmetechie/con10er/internal/store"
	"github.com/callmetechie/con10er/internal/supportlink"
)

// Ending a grant takes effect in memory first: from then on nobody works
// with it and its connection is closed, whether the database answers or not.
// What the database did not store is tried again, by the person or by
// sweepGrants. Until then a small file in the data directory keeps the grant
// closed over a restart.

var errRemoteEndFailed = errStatus(http.StatusServiceUnavailable, "remote_end_failed",
	"Der Support ist getrennt und kommt nicht mehr herein. CON10ER konnte das Ende der Freigabe aber noch nicht speichern. Versuch es bitte gleich noch einmal.")

// unsavedEnd is the end of a grant that the database has not stored yet.
type unsavedEnd struct {
	grant  store.SupportGrant
	ender  *store.User
	reason string
}

// grantClosed reports whether a grant was ended here, stored or not.
func (h *handlers) grantClosed(id string) bool {
	if h.rs == nil {
		return false
	}
	h.rs.mu.Lock()
	defer h.rs.mu.Unlock()
	return h.grantClosedLocked(id)
}

func (h *handlers) grantClosedLocked(id string) bool {
	if h.rs.closed[id] {
		return true
	}
	if f := h.closedGrantFile(id); f != "" {
		_, err := os.Lstat(f)
		return err == nil
	}
	return false
}

func (h *handlers) unsavedEnds() []unsavedEnd {
	h.rs.mu.Lock()
	defer h.rs.mu.Unlock()
	var out []unsavedEnd
	for _, u := range h.rs.unsaved {
		out = append(out, u)
	}
	return out
}

func (h *handlers) closedGrantFile(id string) string {
	if h.opts.DataDir == "" {
		return ""
	}
	return filepath.Join(h.opts.DataDir, "remote-support-ended", filepath.Base(id))
}

type closedGrantNote struct {
	Reason string `json:"reason"`
	By     string `json:"by,omitempty"`
}

// keepGrantClosed remembers over a restart that a grant ended. The file
// counts even when it is empty, e.g. on a full disk.
func (h *handlers) keepGrantClosed(ctx context.Context, id string, n closedGrantNote) {
	f := h.closedGrantFile(id)
	if f == "" {
		return
	}
	err := os.MkdirAll(filepath.Dir(f), 0o700)
	if err == nil {
		b, _ := json.Marshal(n)
		err = os.WriteFile(f, b, 0o600)
	}
	if err != nil {
		h.log.ErrorContext(ctx, "remembering the end of a support grant failed", "grant", id, "error", err)
	}
}

// storedEnd reads who ended a grant, and why, from before a restart.
func (h *handlers) storedEnd(ctx context.Context, id string) (ender *store.User, reason string) {
	n := closedGrantNote{}
	if b, err := os.ReadFile(h.closedGrantFile(id)); err == nil { //nolint:gosec // G304: below the data directory
		_ = json.Unmarshal(b, &n)
	}
	if n.By != "" {
		if u, err := h.opts.Store.GetUser(store.Unscoped(ctx), n.By); err == nil {
			ender = &u
		}
	}
	if n.Reason == "" {
		n.Reason = "revoked"
	}
	return ender, n.Reason
}

// cutGrant closes a grant in memory and its connection, without the database.
func (h *handlers) cutGrant(id string) {
	h.rs.mu.Lock()
	h.rs.closed[id] = true
	c := h.rs.conns[id]
	h.rs.mu.Unlock()
	if c == nil {
		return
	}
	c.mu.Lock()
	links := make([]*vendorLink, 0, len(c.vendors))
	for s, vl := range c.vendors {
		links = append(links, vl)
		delete(c.vendors, s)
	}
	c.mu.Unlock()
	// Closes the multiplexer at once: every stream of the support ends with it, and the relay
	// drops the sessions of the installation.
	c.cancel()
	for _, vl := range links {
		closeViewConns(vl.viewID)
		h.endVendorAssist(vl)
	}
}

// endGrant ends a grant: the support is out and the relay connection closed
// when it returns. An error says that the database has not stored all of it;
// sweepGrants then tries again.
func (h *handlers) endGrant(ctx context.Context, g store.SupportGrant, ender *store.User, reason string) error {
	h.cutGrant(g.ID)
	by := "system"
	if ender != nil {
		by = ender.ID
	}
	uctx, cancel := context.WithTimeout(store.Unscoped(context.WithoutCancel(ctx)), storeWriteTimeout)
	defer cancel()
	ok, err := h.opts.Store.EndSupportGrant(uctx, g.ID, time.Now().UTC(), reason, by)
	if err != nil {
		h.keepGrantClosed(ctx, g.ID, closedGrantNote{Reason: reason, By: by})
	} else {
		if f := h.closedGrantFile(g.ID); f != "" {
			_ = os.Remove(f)
		}
		err = h.endVendorViews(uctx, g.ID, ender, reason)
	}
	h.rs.mu.Lock()
	if err != nil {
		h.rs.unsaved[g.ID] = unsavedEnd{grant: g, ender: ender, reason: reason}
	} else {
		delete(h.rs.unsaved, g.ID)
	}
	h.rs.mu.Unlock()
	if ok {
		if cur, err := h.opts.Store.GetSupportGrant(uctx, g.ID); err == nil {
			g = cur // the support person may have been bound since
		}
		actx := withActor(context.WithoutCancel(ctx), actor{Type: "system", Name: "system"})
		if ender != nil {
			actx = context.WithValue(context.WithoutCancel(ctx), ctxPrincipal, &principal{User: *ender})
		}
		for _, t := range g.TenantIDs {
			h.audit(actx, auditEntry{Action: "support.remote.end", ResourceType: "support_grant", ResourceID: g.ID, ResourceName: "Fernsupport",
				Outcome: outcomeSuccess, TenantID: t, Details: map[string]any{"reason": reason, "vendor": g.VendorEmail}})
		}
		h.remoteEvent(ctx, g.ID, "disconnect", map[string]string{"text": reason})
	}
	if err != nil {
		h.log.ErrorContext(ctx, "storing the end of a support grant failed, trying again", "grant", g.ID, "reason", reason, "error", err)
	}
	return err
}

// endVendorViews ends the open support views of a grant.
func (h *handlers) endVendorViews(ctx context.Context, grantID string, ender *store.User, reason string) error {
	views, err := h.opts.Store.VendorViews(ctx, grantID)
	if err != nil {
		return err
	}
	var errs []error
	for _, v := range views {
		if v.EndedAt != nil || h.finishView(ctx, v, ender, reason) {
			continue
		}
		if cur, err := h.opts.Store.GetViewSession(ctx, v.ID); err != nil {
			errs = append(errs, err)
		} else if cur.EndedAt == nil {
			errs = append(errs, errors.New("view "+v.ID+" is still open"))
		}
	}
	return errors.Join(errs...)
}

// retryEnds stores the ends that failed before.
func (h *handlers) retryEnds(ctx context.Context) {
	for _, u := range h.unsavedEnds() {
		_ = h.endGrant(ctx, u.grant, u.ender, u.reason) // logged; stays for the next round
	}
}

// remoteOff closes every connection when Fernsupport is off but the grants
// cannot be read. Their end is stored later.
func (h *handlers) remoteOff(ctx context.Context) {
	h.rs.mu.Lock()
	var gs []store.SupportGrant
	for _, c := range h.rs.conns {
		gs = append(gs, c.grant)
	}
	h.rs.mu.Unlock()
	for _, g := range gs {
		_ = h.endGrant(ctx, g, nil, "disabled")
	}
}

// refuseClosed takes back a connection that was accepted while the grant ended.
func (h *handlers) refuseClosed(ctx context.Context, vl *vendorLink, v store.ViewSession) supportlink.Message {
	vl.conn.mu.Lock()
	delete(vl.conn.vendors, vl.secret)
	vl.conn.mu.Unlock()
	h.finishView(ctx, v, nil, "revoked")
	return reject("grant", "Die Freigabe ist beendet")
}
