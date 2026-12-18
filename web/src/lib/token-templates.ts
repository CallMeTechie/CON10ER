/**
 * Templates of the "new API token" dialog (0.6.0): what a token may do, as a few
 * common choices instead of the full permission list. Pure functions without
 * texts, so scripts/test-token-templates.ts can run them with node.
 */
import type { PermissionInfo } from './api/client.ts';

export type TokenTemplateId = 'all' | 'read' | 'deploy' | 'proxy' | 'server' | 'ci' | 'custom';

export interface TokenTemplate {
	id: TokenTemplateId;
	/**
	 * Fixed permissions; 'read' = every *:read the owner holds, 'all' = no
	 * restriction, 'custom' = chosen in the list.
	 */
	permissions: readonly string[] | 'read' | 'all' | 'custom';
}

export const TOKEN_TEMPLATES: readonly TokenTemplate[] = [
	{ id: 'all', permissions: 'all' },
	{ id: 'read', permissions: 'read' },
	{ id: 'deploy', permissions: ['stack:read', 'stack:deploy'] },
	{ id: 'proxy', permissions: ['proxy:read', 'proxy:manage'] },
	{ id: 'server', permissions: ['stack:read', 'stack:deploy', 'proxy:read', 'proxy:manage'] },
	{ id: 'ci', permissions: ['stack:read', 'stack:deploy', 'git:read'] },
	{ id: 'custom', permissions: 'custom' }
];

export function tokenTemplate(id: TokenTemplateId): TokenTemplate {
	return TOKEN_TEMPLATES.find((t) => t.id === id) ?? TOKEN_TEMPLATES[0]!;
}

/** Whether the owner holds a permission (no list: the owner's rights are unknown, allow all). */
export function ownerHas(name: string, allowed: readonly string[] | undefined): boolean {
	return !allowed || allowed.includes(name);
}

/** A read-only permission: "x:read" (stack:secrets.read reveals secrets and does not count). */
export function isReadPermission(name: string): boolean {
	return name.endsWith(':read');
}

/** Permissions of a template the owner does not hold (they make the template unavailable). */
export function templateMissing(
	t: TokenTemplate,
	catalog: readonly PermissionInfo[],
	allowed: readonly string[] | undefined
): string[] {
	if (!Array.isArray(t.permissions)) return [];
	const known = new Set(catalog.map((p) => p.name));
	return t.permissions.filter((p) => !known.has(p) || !ownerHas(p, allowed));
}

/**
 * The restriction a template stands for, in catalog order: undefined = no
 * restriction (all rights of the owner), [] = nothing (custom without choice).
 * Permissions the owner does not hold are never part of it.
 */
export function templatePermissions(
	t: TokenTemplate,
	catalog: readonly PermissionInfo[],
	allowed: readonly string[] | undefined,
	custom: readonly string[] = []
): string[] | undefined {
	if (t.permissions === 'all') return undefined;
	const has = (n: string) => ownerHas(n, allowed);
	let pick: (n: string) => boolean;
	if (t.permissions === 'read') pick = isReadPermission;
	else if (t.permissions === 'custom') pick = (n) => custom.includes(n);
	else {
		const fixed = t.permissions;
		pick = (n) => fixed.includes(n);
	}
	return catalog.map((p) => p.name).filter((n) => pick(n) && has(n));
}

/** Catalog entries matching a search (name or label, case-insensitive; all words). */
export function matchPermission(p: PermissionInfo, label: string, query: string): boolean {
	const words = query.toLowerCase().split(/\s+/).filter(Boolean);
	if (!words.length) return true;
	const text = `${p.name} ${label} ${p.description}`.toLowerCase();
	return words.every((w) => text.includes(w));
}

/** The handbook guide on tokens for automation (linked from the dialog). */
export const TOKEN_GUIDE = 'zugriff/api-token-automatisierung';
