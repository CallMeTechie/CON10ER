/**
 * Tenants (Mandanten, M35) and four-eyes approvals (0.4.0) in the web interface.
 *
 * The server decides everything: the active tenant comes from the session (platform
 * administrators switch it in the sidebar), every list is filtered there. The UI only
 * shows the switcher and the pages to people who may use them.
 */
import { goto, invalidateAll } from '$app/navigation';
import { api, call } from '#lib/api/client.ts';
import type { components } from './api/schema';
import { m } from '#lib/i18n.ts';
import { session } from '#lib/session.svelte.ts';
import { environmentSelection, shellData } from '#lib/shell.svelte.ts';

type S = components['schemas'];
export type Tenant = S['Tenant'];
export type TenantDetail = S['TenantDetail'];
export type TenantList = S['TenantList'];
export type TenantRef = S['TenantRef'];
export type TenantHost = S['TenantHost'];
export type TenantUser = S['TenantUser'];
export type TenantAddress = S['TenantAddress'];
export type TenantAddressList = S['TenantAddressList'];
export type ServerAddress = S['ServerAddress'];
export type MeTenant = S['MeTenant'];
export type ApprovalRule = S['ApprovalRule'];
export type ApprovalRuleName = S['ApprovalRuleName'];
export type ApprovalRuleList = S['ApprovalRuleList'];
export type UserApprovalDecision = S['UserApprovalDecision'];

/** The tenant every installation has; data from before 0.4.0 belongs to it. */
export const DEFAULT_TENANT = 'default';

/** Tenant information of the signed-in user. */
export function meTenant(): MeTenant | undefined {
	return session.me?.tenant;
}

/** Platform administrators switch tenants and see the tenant pages. */
export function isPlatformAdmin(): boolean {
	return session.me?.tenant?.platformAdmin ?? false;
}

/** Initials of a tenant name ("Kanzlei Weber" → "KW"). */
export function tenantInitials(name: string): string {
	const words = name
		.replace(/[^\p{L}\p{N} ]/gu, ' ')
		.split(/\s+/)
		.filter(Boolean);
	const first = words[0] ?? '';
	const last = words[words.length - 1] ?? '';
	if (!first) return '?';
	if (words.length === 1) return first.slice(0, 2).toUpperCase();
	return ((first[0] ?? '') + (last[0] ?? '')).toUpperCase();
}

/** Colour classes of a tenant badge: grey for the default tenant, else stable by ID. */
const PALETTE = ['bg-[#0e7490]', 'bg-[#b45309]', 'bg-[#7c3aed]', 'bg-[#15803d]', 'bg-[#be185d]'];
export function tenantColor(id: string): string {
	if (!id || id === DEFAULT_TENANT) return 'bg-[#475467]';
	// In the order the tenants were created (the server lists them so), else by ID.
	const order = (session.me?.tenant?.tenants ?? []).filter((t) => t.id !== DEFAULT_TENANT);
	const i = order.findIndex((t) => t.id === id);
	if (i >= 0) return PALETTE[i % PALETTE.length] ?? 'bg-[#475467]';
	let h = 0;
	for (const c of id) h = (h * 31 + c.charCodeAt(0)) >>> 0;
	return PALETTE[h % PALETTE.length] ?? 'bg-[#475467]';
}

/** Switches the active tenant ("" is the platform view) and reloads the data of the page. */
export async function switchTenant(id: string, to?: string): Promise<void> {
	const me = await call(api.PUT('/auth/me/tenant', { body: { tenantId: id } }));
	session.me = me;
	// The environment chosen in the switcher belongs to the old tenant.
	environmentSelection.set('');
	environmentSelection.version++;
	void shellData.refresh();
	if (to) await goto(to);
	else await invalidateAll();
}

/** "4 von 40", "4 · unbegrenzt". */
export function quotaText(used: number, quota: number): string {
	return quota > 0 ? m.ten_quota_of({ used, quota }) : m.ten_quota_unlimited_of({ used });
}

/** Percentage of a quota (undefined when unlimited). */
export function quotaPercent(used: number, quota: number): number | undefined {
	if (!quota || quota <= 0) return undefined;
	return Math.min(100, Math.round((used / quota) * 100));
}

/** Status of a tenant for the chip: suspended, addresses to check, active. */
export function tenantState(t: Tenant): 'suspended' | 'check' | 'active' {
	if (t.status === 'suspended') return 'suspended';
	if (t.addresses.some((a: TenantAddress) => a.checkStatus !== 'ok')) return 'check';
	return 'active';
}

/** Display text of a four-eyes rule. */
export function ruleTitle(rule: ApprovalRuleName): string {
	switch (rule) {
		case 'host_terminal':
			return m.fe_rule_host_terminal();
		case 'deploy':
			return m.fe_rule_deploy();
		case 'assistant_critical':
			return m.fe_rule_assistant_critical();
		case 'backup_restore':
			return m.fe_rule_backup_restore();
		case 'vault_write':
			return m.fe_rule_vault_write();
	}
}

export function ruleText(rule: ApprovalRuleName): string {
	switch (rule) {
		case 'host_terminal':
			return m.fe_rule_host_terminal_text();
		case 'deploy':
			return m.fe_rule_deploy_text();
		case 'assistant_critical':
			return m.fe_rule_assistant_critical_text();
		case 'backup_restore':
			return m.fe_rule_backup_restore_text();
		case 'vault_write':
			return m.fe_rule_vault_write_text();
	}
}
