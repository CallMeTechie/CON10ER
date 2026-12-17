package edge

import "context"

// DNS01 answers dns-01 challenges (M36) through functions, so that the
// server can write them into its own DNS server, a delegation target or a
// DNS server of the customer (RFC 2136).
type DNS01 struct {
	// Set writes the TXT value for domain (the name is _acme-challenge.<domain>
	// or the target of its CNAME); Unset removes it.
	Set   func(ctx context.Context, domain, value string) error
	Unset func(ctx context.Context, domain, value string) error
	// Check (optional) runs before an order: an error means "not ready yet".
	Check func(ctx context.Context, domain string) error
	// Visible (optional) waits until the value can be seen.
	Visible func(ctx context.Context, domain, value string) error
}

// Type implements Solver.
func (d *DNS01) Type() string { return "dns-01" }

// Present implements Solver.
func (d *DNS01) Present(ctx context.Context, domain, _, keyAuth string) error {
	return d.Set(ctx, domain, keyAuth)
}

// CleanUp implements Solver.
func (d *DNS01) CleanUp(ctx context.Context, domain, _, keyAuth string) error {
	return d.Unset(ctx, domain, keyAuth)
}

// Ready implements Preparer.
func (d *DNS01) Ready(ctx context.Context, domain string) error {
	if d.Check == nil {
		return nil
	}
	return d.Check(ctx, domain)
}

// Wait implements Waiter.
func (d *DNS01) Wait(ctx context.Context, domain, keyAuth string) error {
	if d.Visible == nil {
		return nil
	}
	return d.Visible(ctx, domain, keyAuth)
}

// ChallengeName is where the TXT record of a dns-01 challenge for domain lives.
func ChallengeName(domain string) string { return "_acme-challenge." + domain }
