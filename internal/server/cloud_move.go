package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/cloudproxy"
	"github.com/callmetechie/con10er/internal/store"
)

// Moving stacks in CON10ER Cloud to another host of the operator: one stack,
// all of a host, or those of a host that is gone from their backups.
//
// Every item of a move (stacks that share volumes or networks) goes through
// phases that are written down before the work they stand for begins:
//
//	queued   nothing happened
//	prepare  images, volumes and containers come into being on the target, the source runs
//	stop     the source stops, its data is copied and compared
//	start    the source stands still, the target starts
//	moved    the stacks belong to the target; what is left of the source is on
//	         record as a removal, written in the same transaction
//	undo     the target is cleared, then the source starts again
//
// Until "moved" everything belongs to the source, and only what was made on
// the target is ever removed. The source starts again only when nothing runs
// on the target any more. After a restart of the server whatever is between
// prepare and undo is undone and then tried once more.
// Customers read "Wartung läuft" at most.

const (
	cloudUpkeepText  = "Wartung läuft, gleich wieder da."
	cloudUpkeepLater = 2 * time.Minute

	cloudMoveTries  = 2               // after restarts of the server
	cloudMoveWait   = 3 * time.Minute // for a host that may just be reconnecting
	cloudMovesShown = 10
	cloudMovesKept  = 90 * 24 * time.Hour
)

// cloudLostGrace is how long after a start of the server nobody may say that a
// host is lost: the agents are only just coming back. Changed by tests.
var cloudLostGrace = 2 * time.Minute

var errCloudUpkeep = errStatus(http.StatusConflict, "maintenance", cloudUpkeepText)

// moveError is why an item did not work, for the operator. detail is what a
// program said, if that helps.
type moveError struct {
	code   string
	detail string
	err    error
}

func (e *moveError) Error() string {
	s := cloudMoveTexts[e.code]
	if e.detail != "" {
		s += " (" + e.detail + ")"
	}
	if e.err != nil {
		s += ": " + e.err.Error()
	}
	return s
}

func (e *moveError) Unwrap() error { return e.err }

func moveFails(code string, err error, detail ...string) error {
	return &moveError{code: code, detail: truncate(strings.Join(detail, ", "), 400), err: err}
}

// cloudMoveTexts are the reasons; the interface has them in its languages.
var cloudMoveTexts = map[string]string{
	"busy":           "Am Stack läuft gerade ein Vorgang",
	"no_place":       "Kein anderer Host hat genug freie Plätze",
	"no_disk":        "Kein anderer Host hat genug freien Speicherplatz",
	"other_cpu":      "Der andere Host hat eine andere Prozessor-Art",
	"names_taken":    "Auf dem anderen Host gibt es schon Volumes oder Container mit diesen Namen",
	"source_offline": "Der bisherige Host antwortet nicht",
	"target_offline": "Der andere Host antwortet nicht",
	"source_back":    "Der alte Host ist wieder da",
	"image":          "Ein Image ließ sich nicht übertragen",
	"file":           "Die Compose-Datei lässt sich so nicht mehr starten",
	"create":         "Die Container ließen sich nicht anlegen",
	"stop":           "Die Container ließen sich nicht anhalten",
	"copy":           "Die Daten ließen sich nicht übertragen",
	"compare":        "Die Daten auf dem anderen Host stimmen nicht mit dem Original überein",
	"not_ready":      "Der Stack ist auf dem anderen Host nicht bereit geworden",
	"backup":         "Die Sicherung ließ sich nicht einspielen",
	"no_backup":      "Es gibt keine Sicherung",
	"changed":        "Am Stack hat sich währenddessen etwas geändert",
	"gone":           "Den Stack gibt es nicht mehr",
	"canceled":       "Abgebrochen",
	"interrupted":    "CON10ER wurde währenddessen neu gestartet",
	"failed":         "Ein unerwarteter Fehler",
}

// moveDetail is what putting things right needs. Names are without prefix.
type moveDetail struct {
	// Source and Target are the places; Target.EnvID is empty before there is one.
	Source store.CloudSlot `json:"source"`
	Target store.CloudSlot `json:"target"`
	// NewSlot: the place on the target was made for this move.
	NewSlot bool `json:"newSlot,omitempty"`
	// Lost: the source is gone, the data comes from backups.
	Lost     bool     `json:"lost,omitempty"`
	Projects []string `json:"projects,omitempty"`
	Networks []string `json:"networks,omitempty"`
	// Volumes are the named ones made on the target, with the time.
	Volumes []store.CloudCleanupVolume `json:"volumes,omitempty"`
	// SourceVolumes are the named ones that go, with the time they were made.
	SourceVolumes []store.CloudCleanupVolume `json:"sourceVolumes,omitempty"`
	// Containers are the names on the source.
	Containers []string `json:"containers,omitempty"`
	// TargetGone: the operator gave the target up; what is there is removed
	// should it come back.
	TargetGone bool `json:"targetGone,omitempty"`
}

// moveState is what is on its way now.
type moveState struct {
	mu     sync.Mutex
	since  time.Time              // start of the server
	active map[string]*activeMove // by item
	runs   map[string]*moveRun    // by move
}

type moveRun struct {
	cancel context.CancelFunc
	done   chan struct{}
}

// activeMove is an item between prepare and undo. Its fields change under
// moveState.mu.
type activeMove struct {
	item        store.CloudMoveItem
	d           moveDetail
	hosts       []string // addresses of the stacks
	bytes, size atomic.Int64
}

func (h *handlers) moves() *moveState { return &h.cloud.moving }

func (m *moveState) any(fn func(a *activeMove) bool) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, a := range m.active {
		if fn(a) {
			return true
		}
	}
	return false
}

func (a *activeMove) has(project string) bool {
	return slices.ContainsFunc(a.item.Stacks, func(s store.CloudMoveStackRef) bool { return s.Name == project })
}

// stack reports whether a stack is on its way.
func (m *moveState) stack(id string) bool {
	return m.any(func(a *activeMove) bool {
		return slices.ContainsFunc(a.item.Stacks, func(s store.CloudMoveStackRef) bool { return s.ID == id })
	})
}

// project reports whether a project of a place, on either side, is on its way.
func (m *moveState) project(envID, name string) bool {
	return m.any(func(a *activeMove) bool {
		return (a.d.Source.EnvID == envID || a.d.Target.EnvID == envID) && a.has(name)
	})
}

func (m *moveState) onHost(hostEnvID, prefix, name string) bool {
	return m.any(func(a *activeMove) bool {
		return (a.d.Source.HostEnvID == hostEnvID || a.d.Target.HostEnvID == hostEnvID) && a.d.Source.Prefix == prefix && a.has(name)
	})
}

// down reports whether a project of a place stands still for a move.
func (m *moveState) down(envID, name string) bool {
	return m.any(func(a *activeMove) bool {
		return a.d.Source.EnvID == envID && (a.item.Phase != store.CloudMovePrepare || a.d.Lost) && a.has(name)
	})
}

// address reports whether a URL or host name leads to a stack on its way.
func (m *moveState) address(target string) bool {
	host := target
	if u, err := url.Parse(target); err == nil && u.Host != "" {
		host = u.Hostname()
	} else if i := strings.LastIndex(host, ":"); i > 0 {
		host = host[:i]
	}
	return m.any(func(a *activeMove) bool { return slices.Contains(a.hosts, strings.ToLower(host)) })
}

// job reports whether a job is about a stack on its way.
func (m *moveState) job(envID, target string) bool {
	var t struct {
		StackID   string `json:"stackId"`
		Container string `json:"container"`
	}
	if json.Unmarshal([]byte(target), &t) != nil || t.StackID == "" && t.Container == "" {
		return false
	}
	return t.StackID != "" && m.stack(t.StackID) || t.Container != "" && m.any(func(a *activeMove) bool {
		return a.d.Source.EnvID == envID && slices.Contains(a.d.Containers, t.Container)
	})
}

func (h *handlers) errStackBusy(stackID, text string) error {
	if h.moves().stack(stackID) {
		return errCloudUpkeep
	}
	return errStatus(http.StatusConflict, "busy", text)
}

// upkeepHold is why a stack stands still when CON10ER works on it. That the
// subscription ended says more.
func (h *handlers) upkeepHold(stackID string, why *api.StackHold) *api.StackHold {
	if (why == nil || *why == api.StackHoldResuming) && h.moves().stack(stackID) {
		return ptr(api.StackHoldMaintenance)
	}
	return why
}

// upkeepOf is what a place has that its customer must not see (it is coming
// here or about to go) or change (it is about to be copied).
func (h *handlers) upkeepOf(ctx context.Context, s store.CloudSlot) (hidden, frozen cloudproxy.Objects, err error) {
	add := func(o *cloudproxy.Objects, a *activeMove, vols []store.CloudCleanupVolume) {
		for _, st := range a.item.Stacks {
			o.Projects = append(o.Projects, s.Prefix+st.Name)
		}
		for _, v := range vols {
			o.Volumes = append(o.Volumes, s.Prefix+v.Name)
		}
	}
	h.moves().any(func(a *activeMove) bool {
		switch s.EnvID {
		case a.d.Source.EnvID:
			add(&frozen, a, a.d.SourceVolumes)
		case a.d.Target.EnvID:
			add(&hidden, a, a.d.Volumes)
		}
		return false
	})
	list, err := h.opts.Store.ListCloudCleanups(ctx)
	if err != nil {
		return hidden, frozen, err
	}
	for _, c := range list {
		if c.HostEnvID != s.HostEnvID || c.Prefix != s.Prefix || c.Detail == "" {
			continue
		}
		o := c.Objects()
		if c.Kind != store.CloudCleanupLeft {
			hidden.Projects = append(hidden.Projects, o.Projects...)
		}
		for _, v := range o.Volumes {
			hidden.Volumes = append(hidden.Volumes, v.Name)
		}
	}
	return hidden, frozen, nil
}

// save writes the journal of an item and changes what others see.
func (h *handlers) saveMove(ctx context.Context, a *activeMove, change func()) error {
	m := h.moves()
	m.mu.Lock()
	change()
	raw, err := json.Marshal(a.d)
	a.item.Detail = string(raw)
	item := a.item
	m.mu.Unlock()
	if err != nil {
		return err
	}
	return h.opts.Store.SaveCloudMoveItem(store.Unscoped(context.WithoutCancel(ctx)), item)
}

// hold takes an item into the active ones; everybody who works on its stacks
// finds them busy.
func (h *handlers) holdMove(ctx context.Context, a *activeMove) {
	var hosts []string
	if rows, err := h.opts.Store.ListProxyRoutes(store.Unscoped(ctx), a.item.SourceEnv); err == nil {
		for _, r := range rows {
			if a.has(r.TargetProject) {
				hosts = append(append(hosts, r.Hostname), toRoute(r).Options.Aliases...)
			}
		}
	}
	m := h.moves()
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.active == nil {
		m.active = map[string]*activeMove{}
	}
	a.hosts = hosts
	m.active[a.item.ID] = a
}

func (h *handlers) dropMove(a *activeMove) {
	m := h.moves()
	m.mu.Lock()
	delete(m.active, a.item.ID)
	stacks := a.item.Stacks
	m.mu.Unlock()
	for _, s := range stacks {
		h.ops.done(s.ID)
	}
}

// recallMoves reads what a stopped server was moving.
func (h *handlers) recallMoves() {
	ctx := store.Unscoped(h.bg)
	h.moves().mu.Lock()
	h.moves().since = time.Now()
	h.moves().mu.Unlock()
	items, err := h.opts.Store.ActiveCloudMoveItems(ctx)
	if err != nil {
		h.log.Error("cloud moves", "error", err)
		return
	}
	for _, i := range items {
		a := &activeMove{item: i}
		if err := json.Unmarshal([]byte(i.Detail), &a.d); err != nil {
			h.log.Error("cloud move", "item", i.ID, "error", err)
			continue
		}
		for _, s := range i.Stacks {
			h.ops.start(s.ID, "move-"+i.ID)
		}
		h.holdMove(ctx, a)
	}
}

// resumeMoves goes on with the moves a stopped server left.
func (h *handlers) resumeMoves() {
	ctx := store.Unscoped(h.bg)
	if err := h.opts.Store.PruneCloudMoves(ctx, time.Now().Add(-cloudMovesKept)); err != nil {
		h.log.Warn("cloud moves", "error", err)
	}
	list, err := h.opts.Store.ListCloudMoves(ctx, 0)
	if err != nil {
		h.log.Error("cloud moves", "error", err)
		return
	}
	for _, m := range list {
		h.goMove(m.ID)
	}
}

// goMove runs a move in the background.
func (h *handlers) goMove(id string) {
	ctx, cancel := context.WithCancel(store.Unscoped(h.bg))
	run := &moveRun{cancel: cancel, done: make(chan struct{})}
	m := h.moves()
	m.mu.Lock()
	if m.runs[id] != nil {
		m.mu.Unlock()
		cancel()
		return
	}
	if m.runs == nil {
		m.runs = map[string]*moveRun{}
	}
	m.runs[id] = run
	m.mu.Unlock()
	h.loops.Add(1)
	go func() {
		defer h.loops.Done()
		defer cancel()
		h.runMove(ctx, id)
		m.mu.Lock()
		delete(m.runs, id)
		m.mu.Unlock()
		close(run.done)
	}()
}

// runMove works through the items of a move, one after the other.
func (h *handlers) runMove(ctx context.Context, id string) {
	uctx := store.Unscoped(context.WithoutCancel(ctx))
	warn := func(err error) { h.log.WarnContext(uctx, "cloud move", "move", id, "error", err) }
	mv, err := h.opts.Store.GetCloudMove(uctx, id)
	if err != nil {
		warn(err)
		return
	}
	for _, it := range mv.Items {
		if !it.Active() {
			continue
		}
		m := h.moves()
		m.mu.Lock()
		a := m.active[it.ID]
		m.mu.Unlock()
		if a == nil {
			continue
		}
		// The place on either side may be cut off for good: only the operator
		// can end that, see StartCloudMove with a lost host.
		next := store.CloudMoveQueued
		if mv.Status != store.CloudMoveRunning || it.Attempts >= cloudMoveTries || a.d.TargetGone {
			next = store.CloudMoveFailed
		}
		if h.undoMove(a, next, moveFails("interrupted", nil)); h.bg.Err() != nil {
			return
		}
	}
	for ctx.Err() == nil {
		if mv, err = h.opts.Store.GetCloudMove(uctx, id); err != nil {
			warn(err)
			return
		}
		i := slices.IndexFunc(mv.Items, func(i store.CloudMoveItem) bool { return i.Phase == store.CloudMoveQueued })
		if i < 0 || mv.Status != store.CloudMoveRunning {
			break
		}
		if h.awaitHosts(ctx, mv); ctx.Err() == nil {
			h.moveItem(ctx, mv, mv.Items[i])
		}
	}
	if h.bg.Err() != nil {
		return // it goes on after the restart
	}
	status := mv.Status
	if status == store.CloudMoveRunning {
		status = store.CloudMoveDone
		if ctx.Err() != nil {
			status = store.CloudMoveCanceled
		}
	}
	if err := h.opts.Store.FinishCloudMove(uctx, id, status, time.Now()); err != nil {
		warn(err)
		return
	}
	if mv, err = h.opts.Store.GetCloudMove(uctx, id); err == nil {
		h.tellMoved(uctx, mv)
	}
}

// lostGrace is how long it is still too early to call a host lost.
func (h *handlers) lostGrace() time.Duration {
	h.moves().mu.Lock()
	defer h.moves().mu.Unlock()
	return cloudLostGrace - time.Since(h.moves().since)
}

// awaitHosts gives the hosts of a move time to connect again, after a restart
// of the server or a short cut. What is missing then is a reason to fail.
func (h *handlers) awaitHosts(ctx context.Context, mv store.CloudMove) {
	ready := func() bool {
		if mv.Kind == store.CloudMoveLost {
			if h.lostGrace() > 0 && !h.cloudHostOnline(mv.HostID) {
				return false
			}
		} else if !h.cloudHostOnline(mv.HostID) {
			return false
		}
		if mv.TargetID != "" {
			return h.cloudHostOnline(mv.TargetID)
		}
		online, err := h.onlineCloudHosts(store.Unscoped(ctx))
		return err != nil || slices.ContainsFunc(online, func(id string) bool { return id != mv.HostID })
	}
	for until := time.Now().Add(cloudMoveWait); !ready() && time.Now().Before(until); {
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
	}
}

// moveItem brings one item to its end. Only a stopping server leaves it in
// between.
func (h *handlers) moveItem(ctx context.Context, mv store.CloudMove, it store.CloudMoveItem) {
	uctx := store.Unscoped(context.WithoutCancel(ctx))
	it.Attempts++
	now := time.Now()
	it.StartedAt, it.Code, it.Message = &now, "", ""
	a := &activeMove{item: it}
	end := func(phase string, why error) {
		h.endMove(uctx, a, phase, why)
	}
	stacks, err := h.claimStacks(ctx, a)
	if err != nil {
		if h.bg.Err() != nil {
			return
		}
		end(store.CloudMoveFailed, err)
		return
	}
	if len(stacks) == 0 && len(it.Stacks) > 0 {
		end(store.CloudMoveSkipped, moveFails("gone", nil))
		return
	}
	err = h.tryMove(ctx, mv, a, stacks)
	if err == nil {
		return
	}
	if h.bg.Err() != nil {
		return // undone after the restart
	}
	if ctx.Err() != nil {
		err = moveFails("canceled", nil)
	}
	h.log.WarnContext(uctx, "cloud move: stays where it was", "item", it.ID, "tenant", it.TenantID, "error", err)
	if !a.item.Active() {
		h.dropMove(a)
		end(store.CloudMoveFailed, err)
		return
	}
	h.undoMove(a, store.CloudMoveFailed, err)
}

// endMove records how an item ended.
func (h *handlers) endMove(ctx context.Context, a *activeMove, phase string, why error) {
	var me *moveError
	code, detail := "", ""
	if errors.As(why, &me) {
		code, detail = me.code, me.detail
	} else if why != nil {
		code = "failed"
	}
	if phase == store.CloudMoveQueued {
		code, detail = "", ""
	}
	now := time.Now()
	err := h.saveMove(ctx, a, func() {
		a.item.Phase, a.item.Code, a.item.Message, a.item.TargetHost, a.d = phase, code, detail, "", moveDetail{}
		if phase != store.CloudMoveQueued {
			a.item.FinishedAt = &now
		}
	})
	if err != nil && !isStoreNotFound(err) { // the customer is gone
		h.log.WarnContext(ctx, "cloud move", "item", a.item.ID, "error", err)
	}
}

const cloudMoveBusy = 2 * time.Minute

// claimStacks keeps everybody else away from the stacks of an item and drops
// those that are gone or somewhere else by now.
func (h *handlers) claimStacks(ctx context.Context, a *activeMove) ([]store.Stack, error) {
	ctx, cancel := context.WithTimeout(ctx, cloudMoveBusy)
	defer cancel()
	uctx := store.Unscoped(ctx)
	var out []store.Stack
	var refs []store.CloudMoveStackRef
	free := func() {
		for _, r := range refs {
			h.ops.done(r.ID)
		}
	}
	for _, r := range a.item.Stacks {
		for {
			if _, ok := h.ops.start(r.ID, "move-"+a.item.ID); ok {
				break
			}
			select {
			case <-ctx.Done():
				free()
				return nil, moveFails("busy", nil, r.Name)
			case <-time.After(time.Second):
			}
		}
		s, err := h.opts.Store.GetStack(uctx, r.ID)
		if err != nil && !isStoreNotFound(err) {
			h.ops.done(r.ID)
			free()
			return nil, err
		}
		if err != nil || s.EnvironmentID != a.item.SourceEnv {
			h.ops.done(r.ID)
			continue
		}
		refs, out = append(refs, r), append(out, s)
	}
	if len(refs) > 0 {
		a.item.Stacks = refs
	}
	return out, nil
}

// tellMoved tells the operators how a move ended, once per move.
func (h *handlers) tellMoved(ctx context.Context, mv store.CloudMove) {
	moved, failed := 0, []string{}
	for _, i := range mv.Items {
		switch i.Phase {
		case store.CloudMoveMoved:
			moved += len(i.Stacks)
		case store.CloudMoveFailed:
			failed = append(failed, i.Label+": "+cloudMoveTexts[i.Code])
		}
	}
	title, body := "Umzug fertig: "+mv.HostName, fmt.Sprintf("Umgezogene Stacks: %d.", moved)
	if mv.Status == store.CloudMoveCanceled {
		title = "Umzug abgebrochen: " + mv.HostName
	}
	if n := len(failed); n > 0 {
		body += fmt.Sprintf(" Nicht umgezogen (%d): %s.", n, strings.Join(failed[:min(n, 10)], "; "))
	}
	event := "move_done"
	switch {
	case mv.Status == store.CloudMoveCanceled:
		event = "move_canceled"
	case len(failed) > 0:
		event = "move_failed"
	}
	h.tellOperators(ctx, event+":"+mv.ID, title, body, "host", mv.HostName, "moved", fmt.Sprint(moved), "failed", fmt.Sprint(len(failed)))
}

// stopMovesOf ends the moves of a customer who is about to be deleted. What is
// on the hosts goes with the customer.
func (h *handlers) stopMovesOf(ctx context.Context, tenantID string) error {
	busy := func() (ids []string) {
		h.moves().any(func(a *activeMove) bool {
			if a.item.TenantID == tenantID {
				ids = append(ids, a.item.ID)
			}
			return false
		})
		return ids
	}
	if len(busy()) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, cloudMoveBusy)
	defer cancel()
	for len(busy()) > 0 {
		select {
		case <-ctx.Done():
			return errStatus(http.StatusConflict, "busy", "Ein Stack dieses Kunden zieht gerade um. Versuch es gleich noch einmal oder brich den Umzug ab.")
		case <-time.After(time.Second):
		}
	}
	return nil
}

// ---- operator ----

var errMoveRuns = errStatus(http.StatusConflict, "move_running", "Von diesem Host läuft schon ein Umzug")

func (h *handlers) StartCloudMove(ctx context.Context, req api.StartCloudMoveRequestObject) (api.StartCloudMoveResponseObject, error) {
	p, err := h.requireCloudOperator(ctx)
	if err != nil {
		return nil, err
	}
	uctx := store.Unscoped(ctx)
	b := req.Body
	mv := store.CloudMove{ID: uuid.NewString(), Kind: string(b.Kind), HostID: deref(b.HostId), TargetID: deref(b.TargetHostId), NoBackup: deref(b.WithoutBackup),
		Status: store.CloudMoveRunning, CreatedBy: p.User.Username, CreatedAt: time.Now()}
	if mv.Kind == store.CloudMoveStack {
		s, err := h.opts.Store.GetStack(uctx, deref(b.StackId))
		if err != nil {
			return nil, errStatus(http.StatusNotFound, "not_found", "Stack nicht gefunden")
		}
		sl, err := h.opts.Store.GetCloudSlot(uctx, s.EnvironmentID)
		if err != nil {
			return nil, errStatus(http.StatusNotFound, "not_cloud", "Der Stack läuft nicht in der CON10ER Cloud")
		}
		mv.HostID = sl.HostEnvID
	}
	host, err := h.opts.Store.GetCloudHost(uctx, mv.HostID)
	if err != nil {
		return nil, envNotFound(err)
	}
	mv.HostName = host.Name
	online := h.cloudHostOnline(host.EnvID)
	switch {
	case mv.Kind == store.CloudMoveLost && online:
		return nil, errStatus(http.StatusConflict, "host_online", "Der Host antwortet. Leere ihn, dann bleiben alle Daten auf dem neuesten Stand.")
	case mv.Kind == store.CloudMoveLost && h.lostGrace() > 0:
		return nil, errStatus(http.StatusConflict, "too_early", "CON10ER ist gerade erst gestartet, der Host verbindet sich vielleicht noch. Versuch es in zwei Minuten noch einmal.")
	case mv.Kind != store.CloudMoveLost && !online:
		return nil, errStatus(http.StatusConflict, "host_offline", "Der Host antwortet nicht. Kommt er nicht wieder, bau die Stacks aus ihren Sicherungen neu auf.")
	}
	if mv.TargetID != "" {
		t, err := h.opts.Store.GetCloudHost(uctx, mv.TargetID)
		if err != nil {
			return nil, envNotFound(err)
		}
		switch {
		case t.EnvID == host.EnvID:
			return nil, badRequest("Wähle einen anderen Host")
		case !h.cloudHostOnline(t.EnvID):
			return nil, errStatus(http.StatusConflict, "target_offline", "Der gewählte Host antwortet nicht")
		case t.Drain:
			return nil, errStatus(http.StatusConflict, "target_drained", "Der gewählte Host nimmt keine neuen Stacks an")
		}
	}
	done, ok := h.cloud.keep.rounds.try("move/" + host.EnvID)
	if !ok {
		return nil, errMoveRuns
	}
	defer done()
	open, err := h.opts.Store.ListCloudMoves(uctx, 0)
	if err != nil {
		return nil, err
	}
	if slices.ContainsFunc(open, func(m store.CloudMove) bool { return m.HostID == host.EnvID }) {
		return nil, errMoveRuns
	}
	if mv.Kind == store.CloudMoveLost {
		h.giveUpTarget(uctx, host.EnvID)
	}
	units, err := h.planMove(uctx, host, mv.Kind == store.CloudMoveLost)
	if err != nil {
		return nil, err
	}
	for _, u := range units {
		if mv.Kind == store.CloudMoveStack && !slices.ContainsFunc(u.stacks, func(s store.Stack) bool { return s.ID == deref(b.StackId) }) {
			continue
		}
		it := store.CloudMoveItem{ID: uuid.NewString(), MoveID: mv.ID, Position: len(mv.Items), TenantID: u.slot.TenantID, SourceEnv: u.slot.EnvID,
			Label: h.moveLabel(uctx, u), Phase: store.CloudMoveQueued, BackupAt: u.backupAt}
		for _, s := range u.stacks {
			it.Stacks = append(it.Stacks, store.CloudMoveStackRef{ID: s.ID, Name: s.Name})
		}
		if mv.Kind == store.CloudMoveLost && u.noBackup != "" && !mv.NoBackup {
			it.Phase, it.Code, it.Message = store.CloudMoveFailed, "no_backup", u.noBackup
		}
		mv.Items = append(mv.Items, it)
	}
	if len(mv.Items) == 0 {
		return nil, errStatus(http.StatusConflict, "nothing_to_move", "Auf dem Host liegt nichts, was umziehen könnte")
	}
	// From here on it happens, whether or not somebody waits for the answer.
	uctx = context.WithoutCancel(uctx)
	if mv.Kind != store.CloudMoveStack && !host.Drain {
		if err := h.opts.Store.UpdateCloudHost(uctx, host.EnvID, host.MaxStacks, true); err != nil {
			return nil, err
		}
	}
	if err := h.opts.Store.CreateCloudMove(uctx, mv); err != nil {
		return nil, err
	}
	stacks := 0
	for _, i := range mv.Items {
		stacks += len(i.Stacks)
	}
	h.audit(ctx, auditEntry{Action: "cloud.move.start", ResourceType: "environment", ResourceID: host.EnvID, ResourceName: host.Name, EnvironmentID: host.EnvID,
		Outcome: outcomeSuccess, Details: map[string]any{"kind": mv.Kind, "stacks": stacks, "target": mv.TargetID, "withoutBackup": mv.NoBackup, "move": mv.ID}})
	h.goMove(mv.ID)
	if mv, err = h.opts.Store.GetCloudMove(uctx, mv.ID); err != nil {
		return nil, err
	}
	return api.StartCloudMove202JSONResponse(h.toAPICloudMove(uctx, mv)), nil
}

// giveUpTarget lets items go back that wait for a target which is gone.
func (h *handlers) giveUpTarget(ctx context.Context, hostEnvID string) {
	var waiting []*activeMove
	h.moves().any(func(a *activeMove) bool {
		if a.d.Target.HostEnvID == hostEnvID {
			waiting = append(waiting, a)
		}
		return false
	})
	for _, a := range waiting {
		if err := h.saveMove(ctx, a, func() { a.d.TargetGone = true }); err != nil {
			h.log.WarnContext(ctx, "cloud move", "item", a.item.ID, "error", err)
		}
	}
}

func (h *handlers) moveLabel(ctx context.Context, u moveUnit) string {
	names := []string{}
	for _, s := range u.stacks {
		names = append(names, s.Name)
	}
	label := h.cloudTenantName(ctx, u.slot.TenantID)
	if len(names) > 0 {
		label += " / " + strings.Join(names, ", ")
	}
	return label
}

func (h *handlers) CancelCloudMove(ctx context.Context, req api.CancelCloudMoveRequestObject) (api.CancelCloudMoveResponseObject, error) {
	if _, err := h.requireCloudOperator(ctx); err != nil {
		return nil, err
	}
	uctx := store.Unscoped(ctx)
	mv, err := h.opts.Store.GetCloudMove(uctx, req.MoveId)
	if isStoreNotFound(err) {
		return nil, errStatus(http.StatusNotFound, "not_found", "Umzug nicht gefunden")
	}
	if err != nil {
		return nil, err
	}
	if mv.FinishedAt != nil {
		return nil, errStatus(http.StatusConflict, "not_cancelable", "Der Umzug ist schon zu Ende")
	}
	if err := h.opts.Store.CancelCloudMove(uctx, mv.ID); err != nil {
		return nil, err
	}
	m := h.moves()
	m.mu.Lock()
	if r := m.runs[mv.ID]; r != nil {
		r.cancel()
	}
	m.mu.Unlock()
	h.audit(ctx, auditEntry{Action: "cloud.move.cancel", ResourceType: "environment", ResourceID: mv.HostID, ResourceName: mv.HostName, EnvironmentID: mv.HostID,
		Outcome: outcomeSuccess, Details: map[string]any{"move": mv.ID}})
	if mv, err = h.opts.Store.GetCloudMove(uctx, mv.ID); err != nil {
		return nil, err
	}
	return api.CancelCloudMove200JSONResponse(h.toAPICloudMove(uctx, mv)), nil
}

func (h *handlers) ListCloudMoves(ctx context.Context, _ api.ListCloudMovesRequestObject) (api.ListCloudMovesResponseObject, error) {
	if _, err := h.requireCloudOperator(ctx); err != nil {
		return nil, err
	}
	uctx := store.Unscoped(ctx)
	list, err := h.opts.Store.ListCloudMoves(uctx, cloudMovesShown)
	if err != nil {
		return nil, err
	}
	out := api.ListCloudMoves200JSONResponse{}
	for _, m := range list {
		out = append(out, h.toAPICloudMove(uctx, m))
	}
	return out, nil
}

func (h *handlers) toAPICloudMove(ctx context.Context, m store.CloudMove) api.CloudMove {
	out := api.CloudMove{Id: m.ID, Kind: api.CloudMoveKind(m.Kind), HostId: m.HostID, HostName: m.HostName, Status: api.CloudMoveStatus(m.Status),
		CreatedAt: m.CreatedAt.UTC(), CreatedBy: m.CreatedBy, FinishedAt: m.FinishedAt, Items: []api.CloudMoveItem{}}
	if m.Status == store.CloudMoveCanceled && m.FinishedAt == nil {
		out.Status = api.CloudMoveStatusCanceling
	}
	names := map[string]string{}
	if hosts, err := h.opts.Store.ListCloudHosts(ctx); err == nil {
		for _, c := range hosts {
			names[c.EnvID] = c.Name
		}
	}
	for _, i := range m.Items {
		st := api.CloudMoveItemStateMoving
		switch i.Phase {
		case store.CloudMoveQueued:
			st = api.CloudMoveItemStateQueued
		case store.CloudMoveMoved:
			st = api.CloudMoveItemStateMoved
		case store.CloudMoveFailed:
			st = api.CloudMoveItemStateFailed
		case store.CloudMoveSkipped:
			st = api.CloudMoveItemStateSkipped
		case store.CloudMoveUndo:
			st = api.CloudMoveItemStateReturning
		}
		item := api.CloudMoveItem{Id: i.ID, Label: i.Label, State: st, Stacks: len(i.Stacks), TargetName: nonEmpty(names[i.TargetHost]), BackupAt: i.BackupAt,
			Detail: nonEmpty(i.Message)}
		if i.Code != "" {
			item.Code, item.Message = &i.Code, ptr(cloudMoveTexts[i.Code])
		}
		if i.Active() {
			item.Phase = ptr(api.CloudMoveItemPhase(i.Phase))
			h.moves().any(func(a *activeMove) bool {
				if a.item.ID == i.ID && a.size.Load() > 0 {
					item.Percent = ptr(int(min(100, a.bytes.Load()*100/a.size.Load())))
				}
				return false
			})
		}
		out.Items = append(out.Items, item)
	}
	return out
}

func (h *handlers) ListCloudHostStacks(ctx context.Context, req api.ListCloudHostStacksRequestObject) (api.ListCloudHostStacksResponseObject, error) {
	if _, err := h.requireCloudOperator(ctx); err != nil {
		return nil, err
	}
	uctx := store.Unscoped(ctx)
	host, err := h.opts.Store.GetCloudHost(uctx, req.EnvId)
	if err != nil {
		return nil, envNotFound(err)
	}
	online := h.cloudHostOnline(host.EnvID)
	units, err := h.planMove(uctx, host, !online)
	if err != nil {
		return nil, err
	}
	out := api.CloudHostStacks{Online: online, Stacks: []api.CloudHostStack{}}
	for _, u := range units {
		if len(u.stacks) == 0 {
			out.LooseVolumes = ptr(deref(out.LooseVolumes) + len(u.volumes))
		}
		for _, s := range u.stacks {
			x := api.CloudHostStack{Id: s.ID, Name: s.Name, CustomerName: h.cloudTenantName(uctx, u.slot.TenantID), With: []string{}}
			for _, o := range u.stacks {
				if o.ID != s.ID {
					x.With = append(x.With, o.Name)
				}
			}
			b, has := u.backups[s.ID]
			switch {
			case s.ActiveRevision == nil:
				x.Backup = api.CloudHostStackBackupNotNeeded
			case has:
				x.Backup, x.BackupAt = api.CloudHostStackBackupOk, ptr(b.CreatedAt.UTC())
			default:
				x.Backup = api.CloudHostStackBackupNone
			}
			out.Stacks = append(out.Stacks, x)
		}
	}
	return api.ListCloudHostStacks200JSONResponse(out), nil
}

// DeleteCloudLeftover removes the volumes that waited on a host that came back.
func (h *handlers) DeleteCloudLeftover(ctx context.Context, req api.DeleteCloudLeftoverRequestObject) (api.DeleteCloudLeftoverResponseObject, error) {
	if _, err := h.requireCloudOperator(ctx); err != nil {
		return nil, err
	}
	uctx := store.Unscoped(ctx)
	list, err := h.opts.Store.ListCloudCleanups(uctx)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(list, func(c store.CloudCleanup) bool { return c.ID == req.LeftoverId && c.Kind == store.CloudCleanupLeft })
	if i < 0 {
		return nil, errStatus(http.StatusNotFound, "not_found", "Die alten Daten gibt es nicht mehr")
	}
	c := list[i]
	if err := h.opts.Store.SetCloudCleanup(uctx, c.ID, store.CloudCleanupMoved, c.Detail); err != nil {
		return nil, err
	}
	c.Kind = store.CloudCleanupMoved
	h.audit(ctx, auditEntry{Action: "cloud.leftover.delete", ResourceType: "environment", ResourceID: c.HostEnvID, ResourceName: h.envName(uctx, c.HostEnvID),
		EnvironmentID: c.HostEnvID, Outcome: outcomeSuccess, Details: map[string]any{"volumes": len(c.Objects().Volumes)}})
	_ = h.cloudCleanup(uctx, c) // offline: later
	return api.DeleteCloudLeftover204Response{}, nil
}
