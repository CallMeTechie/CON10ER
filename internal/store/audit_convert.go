package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/callmetechie/con10er/internal/config"
)

// Entries of older releases hashed the names, addresses and user agents
// themselves. ConvertAudit rewrites them once, in small transactions while
// the server runs. The old chain is checked entry by entry on the way: its
// last hash is kept in the first new entry (audit.anchor), the result of
// the check in the entry audit.convert, both part of the new chain. A chain
// that was damaged before stays reported as damaged for good.

const (
	// auditActionAnchor records the end of the old chain.
	auditActionAnchor = "audit.anchor"
	// auditActionConvert records how the conversion ended.
	auditActionConvert = "audit.convert"

	auditConvertBatch = 500
	auditConvertPause = 2 * time.Millisecond

	reasonLink     = "link to previous event does not match"
	reasonContent  = "event content was changed"
	reasonPersonal = "personal data of the event was changed"
	reasonAnchor   = "the end of the converted chain does not match its record"
)

type auditConversion struct {
	lastSeq, convertedSeq, anchorSeq, finishSeq, brokenSeq int64
	lastHash, legacyPrev, newPrev, brokenReason            string
	// eraseValues are addresses of customers deleted before the update; what
	// other entries say about them goes at the end.
	eraseValues []string
}

func (d *DB) loadConversion(ctx context.Context, q querier) (auditConversion, bool, error) {
	var c auditConversion
	var values string
	err := q.QueryRowContext(ctx, `SELECT last_seq, last_hash, converted_seq, legacy_prev, new_prev, anchor_seq, finish_seq, broken_seq,
		broken_reason, erase_values FROM audit_conversion WHERE id = 1`).Scan(&c.lastSeq, &c.lastHash, &c.convertedSeq, &c.legacyPrev,
		&c.newPrev, &c.anchorSeq, &c.finishSeq, &c.brokenSeq, &c.brokenReason, &values)
	if errors.Is(err, sql.ErrNoRows) {
		return c, false, nil
	}
	if err == nil && values != "" {
		_ = json.Unmarshal([]byte(values), &c.eraseValues)
	}
	return c, err == nil, err
}

// anchorOldChain appends the entry audit.anchor as the first one after the
// old chain, once.
func (d *DB) anchorOldChain(ctx context.Context, tx *sql.Tx) error {
	c, ok, err := d.loadConversion(ctx, tx)
	if err != nil || !ok || c.anchorSeq != 0 {
		return err
	}
	e, err := d.systemAudit(ctx, tx, "audit.anchor", map[string]any{"lastSeq": c.lastSeq, "legacyHash": c.lastHash})
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, d.q(`UPDATE audit_conversion SET anchor_seq = ? WHERE id = 1`), e.Seq)
	return err
}

func (d *DB) systemAudit(ctx context.Context, tx *sql.Tx, action string, details map[string]any) (AuditEvent, error) {
	at := time.Now()
	e := AuditEvent{ID: uuid.NewString(), At: at, AtMicros: micros(at), ActorType: "system", ActorName: "system", Action: action,
		ResourceType: "audit", Outcome: "success", Details: encodeDetails(details), TenantID: DefaultTenantID}
	return e, d.appendAuditTx(ctx, tx, &e)
}

// convertInfo is what splitting an old entry needs to know.
type convertInfo struct {
	services map[string]bool // service accounts
	people   map[string]bool // existing people and their names
	cloud    map[string]bool // cloud tenants
	gone     map[string]bool // cloud tenants deleted before
}

func (d *DB) loadConvertInfo(ctx context.Context) (convertInfo, error) {
	in := convertInfo{map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}}
	read := func(q string, fn func(a, b string)) error {
		rows, err := d.QueryContext(ctx, q)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var a, b string
			if err := rows.Scan(&a, &b); err != nil {
				return err
			}
			fn(a, b)
		}
		return rows.Err()
	}
	err := errors.Join(
		read(`SELECT id, kind FROM users`, func(id, kind string) {
			if kind == UserKindService {
				in.services[id] = true
			} else {
				in.people[id] = true
			}
		}),
		read(`SELECT id, kind FROM tenants`, func(id, kind string) { in.cloud[id] = kind == TenantKindCloud }),
		read(`SELECT tenant_id, state FROM cloud_tenants`, func(id, state string) {
			if state == CloudDeleted {
				in.gone[id] = true
			}
		}))
	return in, err
}

// drop removes the parts that would have gone with a customer who was
// deleted before the update, and returns the addresses it saw.
func (in convertInfo) drop(e *AuditEvent) []string {
	own := in.gone[e.TenantID]
	about := e.ResourceType == "tenant" && in.gone[e.ResourceID]
	if !own && !about {
		return nil
	}
	var values []string
	for k, p := range e.parts {
		if k == AuditPartActor && (!own || in.people[e.ActorID]) {
			continue // the operator's people keep their names
		}
		values = append(values, addressesIn(p.name, p.encode())...)
		delete(e.parts, k)
	}
	return values
}

func addressesIn(texts ...string) []string {
	var out []string
	for _, t := range texts {
		for _, m := range emailInText.FindAllStringSubmatch(t, -1) {
			if m[1] != "git" {
				out = append(out, strings.ToLower(strings.TrimPrefix(m[0], "assistant:")))
			}
		}
	}
	return out
}

// AuditConversion tells how far the conversion of old entries is.
type AuditConversion struct {
	Done             bool
	Converted, Total int64
}

// AuditConversionState returns the state of the conversion; Done when there
// is nothing to convert.
func (d *DB) AuditConversionState(ctx context.Context) (AuditConversion, error) {
	c, ok, err := d.loadConversion(ctx, d)
	if err != nil || !ok {
		return AuditConversion{Done: true}, err
	}
	return AuditConversion{Done: c.finishSeq != 0, Converted: c.convertedSeq, Total: c.lastSeq}, nil
}

// ConvertAudit rewrites the entries of the old chain. It continues where
// an earlier call stopped and does nothing once it is done. Only one call
// works at a time; others wait for it. With gentle it leaves time for other
// writers between two transactions.
func (d *DB) ConvertAudit(ctx context.Context, gentle bool) error {
	d.convertMu.Lock()
	defer d.convertMu.Unlock()
	st, err := d.AuditConversionState(ctx)
	if err != nil || st.Done {
		return err
	}
	in, err := d.loadConvertInfo(Unscoped(ctx))
	if err != nil {
		return err
	}
	for done := false; !done; {
		err := retryBusy(ctx, func() (err error) {
			// Appends of this process wait outside of the database.
			d.auditMu.Lock()
			defer d.auditMu.Unlock()
			done, err = d.convertAuditBatch(ctx, in)
			return err
		})
		if err != nil {
			return err
		}
		if gentle && !done {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(auditConvertPause):
			}
		}
	}
	d.auditAnchored.Store(true)
	return nil
}

func (d *DB) convertAuditBatch(ctx context.Context, in convertInfo) (done bool, err error) {
	err = d.InTx(ctx, func(tx *sql.Tx) error {
		if err := d.lockAudit(ctx, tx); err != nil {
			return err
		}
		if err := d.anchorOldChain(ctx, tx); err != nil {
			return err
		}
		c, ok, err := d.loadConversion(ctx, tx)
		if err != nil {
			return err
		}
		if !ok || c.finishSeq != 0 { // another server was faster
			done = true
			return nil
		}
		events, err := d.auditRange(ctx, tx, c.convertedSeq, c.lastSeq, auditConvertBatch)
		if err != nil {
			return err
		}
		if len(events) == 0 {
			done = true
			return d.finishConversion(ctx, tx, c)
		}
		upd, err := tx.PrepareContext(ctx, d.q(`UPDATE audit_events SET actor_name = ?, source_ip = ?, user_agent = ?, resource_id = ?,
			resource_name = ?, details = ?, prev_hash = ?, hash = ?, chain = 2, personal = ? WHERE seq = ?`))
		if err != nil {
			return err
		}
		defer func() { _ = upd.Close() }()
		ins, err := tx.PrepareContext(ctx, d.q(insertAuditPart))
		if err != nil {
			return err
		}
		defer func() { _ = ins.Close() }()
		for i := range events {
			e := &events[i]
			if why := legacyProblem(e, c.legacyPrev); why != "" && c.brokenSeq == 0 {
				c.brokenSeq, c.brokenReason = e.Seq, why
			}
			c.legacyPrev, e.PrevHash = e.Hash, c.newPrev
			e.seal(in.services[e.ActorID], in.cloud[e.TenantID] || in.gone[e.TenantID])
			for _, v := range in.drop(e) {
				if !slices.Contains(c.eraseValues, v) {
					c.eraseValues = append(c.eraseValues, v)
				}
			}
			e.Hash = e.chainHash()
			p := e.plain
			if _, err := upd.ExecContext(ctx, p.actorName, p.sourceIP, p.userAgent, p.resourceID, p.resourceName, p.details,
				e.PrevHash, e.Hash, encodeDigests(e.digests), e.Seq); err != nil {
				return err
			}
			for k, part := range e.parts {
				if _, err := ins.ExecContext(ctx, e.Seq, k, e.AtMicros, part.salt, part.name, part.encode()); err != nil {
					return err
				}
			}
			c.newPrev, c.convertedSeq = e.Hash, e.Seq
		}
		values := ""
		if len(c.eraseValues) > 0 {
			b, _ := json.Marshal(c.eraseValues)
			values = string(b)
		}
		_, err = tx.ExecContext(ctx, d.q(`UPDATE audit_conversion SET converted_seq = ?, legacy_prev = ?, new_prev = ?, broken_seq = ?,
			broken_reason = ?, erase_values = ? WHERE id = 1`), c.convertedSeq, c.legacyPrev, c.newPrev, c.brokenSeq, c.brokenReason, values)
		return err
	})
	return done && err == nil, err
}

// legacyProblem checks an old entry against the chain it was part of.
func legacyProblem(e *AuditEvent, prev string) string {
	switch {
	case e.PrevHash != prev:
		return reasonLink
	case e.legacyHash() != e.Hash:
		return reasonContent
	}
	return ""
}

// finishConversion records the result in the log. From then on the entry
// itself, not the working table, says how the old chain was found.
func (d *DB) finishConversion(ctx context.Context, tx *sql.Tx, c auditConversion) error {
	if c.brokenSeq == 0 && c.legacyPrev != c.lastHash {
		c.brokenSeq, c.brokenReason = c.lastSeq, reasonLink
	}
	details := map[string]any{"lastSeq": c.lastSeq, "legacyHash": c.lastHash, "hash": c.newPrev, "intact": c.brokenSeq == 0}
	if c.brokenSeq != 0 {
		details["brokenAtSeq"], details["reason"] = c.brokenSeq, c.brokenReason
	}
	if len(c.eraseValues) > 0 {
		known, err := d.knownAddresses(ctx, tx, c.eraseValues, "")
		if err != nil {
			return err
		}
		values := slices.DeleteFunc(c.eraseValues, func(v string) bool { return known[v] })
		if _, err := d.eraseAuditValues(ctx, tx, values, ""); err != nil {
			return err
		}
	}
	e, err := d.systemAudit(ctx, tx, "audit.convert", details)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, d.q(`UPDATE audit_conversion SET finish_seq = ?, erase_values = '' WHERE id = 1`), e.Seq); err != nil {
		return err
	}
	return d.setScrubDue(ctx, tx, scrubNow)
}

// auditRange reads the entries after a sequence number, without their
// personal parts.
func (d *DB) auditRange(ctx context.Context, q querier, after, last int64, limit int) ([]AuditEvent, error) {
	rows, err := q.QueryContext(ctx, d.q(`SELECT `+auditColumns+` FROM audit_events e WHERE e.seq > ? AND e.seq <= ? ORDER BY e.seq LIMIT ?`),
		after, last, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]AuditEvent, 0, limit)
	for rows.Next() {
		e, err := scanAudit(rows, false)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// AuditVerification is the result of VerifyAudit.
type AuditVerification struct {
	OK          bool
	Checked     int64
	BrokenAtSeq int64
	Reason      string
	// Before is set when the chain was already damaged before its entries
	// were converted; the entries since then are intact.
	Before bool
	// Erased counts entries whose personal data was deleted.
	Erased int64
	// Converting is set while entries of the old chain are left.
	Converting bool
}

const auditVerifyPage = 2000

// VerifyAudit walks the whole chain and checks every link and hash, and the
// personal data that still exists against its digest.
func (d *DB) VerifyAudit(ctx context.Context) (AuditVerification, error) {
	var v AuditVerification
	opts := &sql.TxOptions{ReadOnly: true}
	if d.Driver == config.DriverPostgres {
		opts.Isolation = sql.LevelRepeatableRead // one snapshot for all pages
	}
	err := d.inTx(ctx, opts, func(tx *sql.Tx) (err error) {
		v, err = d.verifyAudit(ctx, tx)
		return err
	})
	return v, err
}

func (d *DB) verifyAudit(ctx context.Context, tx *sql.Tx) (AuditVerification, error) {
	c, converted, err := d.loadConversion(ctx, tx)
	if err != nil {
		return AuditVerification{}, err
	}
	v := AuditVerification{OK: true, Converting: converted && c.finishSeq == 0}
	broken := func(seq int64, why string) (AuditVerification, error) {
		return AuditVerification{Checked: v.Checked, BrokenAtSeq: seq, Reason: why, Erased: v.Erased, Converting: v.Converting}, nil
	}
	var (
		prev, oldEnd = GenesisHash, "" // oldEnd: hash of the last converted entry
		passed       = !converted      // the end of the old chain is behind us
		inOld        bool              // reading entries that are not converted yet
		finish       *AuditEvent
		after        int64
	)
	for {
		events, err := d.auditRange(ctx, tx, after, 1<<62, auditVerifyPage)
		if err != nil {
			return v, err
		}
		if len(events) == 0 {
			break
		}
		last := events[len(events)-1].Seq
		parts, err := d.auditPartRows(ctx, tx, after, last)
		if err != nil {
			return v, err
		}
		for i := range events {
			e := &events[i]
			v.Checked++
			if !passed && e.Seq > c.lastSeq {
				// The first entry after the old chain names its last hash.
				passed = true
				if !inOld {
					oldEnd = prev
				} else if prev != c.lastHash && c.brokenSeq == 0 {
					c.brokenSeq, c.brokenReason = c.lastSeq, reasonLink
				}
				if e.Seq != c.anchorSeq || e.Action != auditActionAnchor || e.PrevHash != c.lastHash || (!inOld && oldEnd != c.newPrev) {
					return broken(e.Seq, reasonAnchor)
				}
				prev = c.lastHash
			}
			if e.chain == 1 {
				if passed || !v.Converting || e.Seq <= c.convertedSeq {
					return broken(e.Seq, reasonContent)
				}
				if !inOld {
					if prev != c.newPrev {
						return broken(e.Seq, reasonAnchor)
					}
					inOld, prev = true, c.legacyPrev
				}
				if why := legacyProblem(e, prev); why != "" && c.brokenSeq == 0 {
					c.brokenSeq, c.brokenReason = e.Seq, why
				}
				prev = e.Hash
				continue
			}
			switch {
			case e.PrevHash != prev:
				return broken(e.Seq, reasonLink)
			case e.chainHash() != e.Hash:
				return broken(e.Seq, reasonContent)
			}
			gone := false
			for _, k := range auditParts {
				got, ok := parts[[2]int64{e.Seq, int64(k)}]
				switch {
				case ok && got != e.digests[k]:
					return broken(e.Seq, reasonPersonal)
				case !ok && e.digests[k] != "":
					gone = true
				}
			}
			if gone {
				v.Erased++
			}
			if converted && e.Seq == c.finishSeq {
				finish = e
			}
			prev = e.Hash
		}
		after = last
	}
	if !converted {
		return v, nil
	}
	if !passed && v.Checked > 0 && !v.Converting {
		return broken(c.lastSeq, reasonAnchor)
	}
	brokenSeq, reason := c.brokenSeq, c.brokenReason
	if !v.Converting {
		// The entry in the chain counts, not the working table.
		var r struct {
			Hash        string `json:"hash"`
			LegacyHash  string `json:"legacyHash"`
			Intact      bool   `json:"intact"`
			BrokenAtSeq int64  `json:"brokenAtSeq"`
			Reason      string `json:"reason"`
		}
		if finish == nil || finish.Action != auditActionConvert || json.Unmarshal([]byte(finish.Details), &r) != nil ||
			r.Hash != oldEnd || r.LegacyHash != c.lastHash {
			return broken(c.finishSeq, reasonAnchor)
		}
		brokenSeq, reason = 0, ""
		if !r.Intact {
			brokenSeq, reason = r.BrokenAtSeq, r.Reason
		}
	}
	if brokenSeq != 0 {
		v.OK, v.Before, v.BrokenAtSeq, v.Reason = false, true, brokenSeq, reason
	}
	return v, nil
}

// auditPartRows returns the digests of the stored parts of a range.
func (d *DB) auditPartRows(ctx context.Context, tx *sql.Tx, after, last int64) (map[[2]int64]string, error) {
	rows, err := tx.QueryContext(ctx, d.q(`SELECT seq, part, salt, name, data FROM audit_personal WHERE seq > ? AND seq <= ?`), after, last)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[[2]int64]string{}
	for rows.Next() {
		var seq int64
		var part int
		var salt, name, data string
		if err := rows.Scan(&seq, &part, &salt, &name, &data); err != nil {
			return nil, err
		}
		out[[2]int64{seq, int64(part)}] = auditDigest(part, salt, name, data)
	}
	return out, rows.Err()
}
