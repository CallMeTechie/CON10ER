package server

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/callmetechie/con10er/internal/fullbackup"
	"github.com/callmetechie/con10er/internal/store"
)

// The backup key of a tenant or the server (Sicherungsschlüssel): set up
// with a passphrase, which also yields the one-time recovery code.

var errNoBackupKey = errStatus(409, "no_backup_key", "Noch kein Sicherungsschlüssel eingerichtet – bitte zuerst eine Passphrase festlegen")

// fbKey returns the backup key of a scope.
func (h *handlers) fbKey(ctx context.Context, scope string) (fullbackup.BackupKey, error) {
	k, err := h.opts.Store.GetFullBackupKey(store.Unscoped(ctx), scope)
	if isStoreNotFound(err) {
		return fullbackup.BackupKey{}, errNoBackupKey
	}
	if err != nil {
		return fullbackup.BackupKey{}, err
	}
	out := fullbackup.BackupKey{Public: k.PublicKey}
	if err := json.Unmarshal([]byte(k.Slots), &out.Slots); err != nil {
		return out, err
	}
	return out, nil
}

// fbSetupKey creates the backup key of a scope and returns the recovery
// code (shown once). An existing key is replaced only with replace (its
// old files then need the old passphrase or code).
func (h *handlers) fbSetupKey(ctx context.Context, scope, passphrase, by string, replace bool) (store.FullBackupKey, string, error) {
	ctx = store.Unscoped(ctx)
	if _, err := h.opts.Store.GetFullBackupKey(ctx, scope); err == nil && !replace {
		return store.FullBackupKey{}, "", errStatus(409, "key_exists", "Der Sicherungsschlüssel ist schon eingerichtet")
	}
	k, code, err := fullbackup.NewBackupKey(passphrase)
	if err != nil {
		return store.FullBackupKey{}, "", badRequest(errMessage(err))
	}
	slots, _ := json.Marshal(k.Slots)
	now := time.Now().UTC()
	rec := store.FullBackupKey{Scope: scope, PublicKey: k.Public, Fingerprint: k.Fingerprint(), Slots: string(slots), PassphraseSetAt: now,
		PassphraseSetBy: by, RecoverySetAt: now, RecoveryMask: fullbackup.MaskRecoveryCode(code), CreatedAt: now}
	return rec, code, h.opts.Store.PutFullBackupKey(ctx, rec)
}

// fbRewrapKey changes the passphrase (secret: current passphrase or the
// recovery code) or issues a new recovery code (secret: passphrase).
func (h *handlers) fbRewrapKey(ctx context.Context, scope, secret, kind, newPassphrase, by string) (store.FullBackupKey, string, error) {
	ctx = store.Unscoped(ctx)
	rec, err := h.opts.Store.GetFullBackupKey(ctx, scope)
	if isStoreNotFound(err) {
		return rec, "", errNoBackupKey
	}
	if err != nil {
		return rec, "", err
	}
	k, err := h.fbKey(ctx, scope)
	if err != nil {
		return rec, "", err
	}
	priv, err := k.Unlock(secret)
	if errors.Is(err, fullbackup.ErrWrongSecret) {
		return rec, "", errStatus(403, "wrong_secret", "Passphrase oder Wiederherstellungscode passt nicht")
	}
	if err != nil {
		return rec, "", err
	}
	nk, code, err := k.Rewrap(priv, kind, newPassphrase)
	if err != nil {
		return rec, "", badRequest(errMessage(err))
	}
	slots, _ := json.Marshal(nk.Slots)
	rec.Slots = string(slots)
	now := time.Now().UTC()
	if kind == fullbackup.SlotPassphrase {
		rec.PassphraseSetAt, rec.PassphraseSetBy = now, by
	} else {
		rec.RecoverySetAt, rec.RecoveryMask = now, fullbackup.MaskRecoveryCode(code)
	}
	return rec, code, h.opts.Store.PutFullBackupKey(ctx, rec)
}
