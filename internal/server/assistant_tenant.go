package server

import (
	"context"

	"github.com/callmetechie/con10er/internal/store"
)

// What the assistant may do (levels, tools, access, hosts, emergency stop) and
// its execution rules with the maintenance windows belong to each tenant
// (0.6.0); the connection to the model provider (URL, model, API key) stays a
// server setting. The tenant is the one ctx is scoped to; unscoped work (the
// platform view, background work without a tenant) uses the default tenant.

// settingsTenant is the tenant whose assistant settings apply in ctx.
func settingsTenant(ctx context.Context) string {
	if t, ok := store.TenantFrom(ctx); ok {
		return t
	}
	return store.DefaultTenantID
}

func (h *handlers) tenantSetting(ctx context.Context, key string) (string, bool, error) {
	return h.opts.Store.LookupTenantSetting(store.Unscoped(ctx), settingsTenant(ctx), key)
}

func (h *handlers) setTenantSetting(ctx context.Context, key, value string) error {
	return h.opts.Store.SetTenantSetting(store.Unscoped(ctx), settingsTenant(ctx), key, value)
}
