/**
 * "Ansicht übernehmen" (0.6.0): the operator sees CON10ER for a limited time as a tenant
 * administrator, a certain user or a provider. The server holds the view (bound to the
 * operator's session) and decides everything; the interface shows the frame, the bar and the
 * card, hides the operator's own tools and records which pages were opened.
 */
import { api, call } from '#lib/api/client.ts';
import type { components } from '#lib/api/schema.d.ts';
import { m } from '#lib/i18n.ts';
import type { Level } from '#lib/settings-nav.ts';
import { session } from '#lib/session.svelte.ts';

type S = components['schemas'];
export type ViewSession = S['ViewSession'];
export type ViewTargets = S['ViewTargets'];
export type ViewExplanation = S['ViewExplanation'];
export type SupportAccessRules = S['SupportAccessRules'];
export type UserNotice = S['UserNotice'];

/**
 * Colour of a view: green a user, indigo a tenant administrator, purple a provider, red the
 * vendor's remote support (Fernsupport).
 */
export function viewLevel(v: Pick<ViewSession, 'kind'>): Level {
	if (v.kind === 'vendor') return 'vendor';
	return v.kind === 'user' ? 'me' : v.kind === 'provider' ? 'provider' : 'tenant';
}

/** Light text colour on the dark sidebar, per level of a view. */
export const VIEW_LIGHT: Record<string, string> = {
	me: 'text-[#86efac]',
	tenant: 'text-[#a5b4fc]',
	provider: 'text-[#d8b4fe]',
	vendor: 'text-[#fda4af]'
};

/** The view of the session, if any. */
export function currentView(): ViewSession | undefined {
	return session.me?.view;
}

/** A ticking clock for the remaining minutes. */
class ViewClock {
	now = $state(Date.now());
	#timer: ReturnType<typeof setInterval> | undefined;
	start() {
		this.#timer ??= setInterval(() => (this.now = Date.now()), 15_000);
	}
	stop() {
		if (this.#timer) clearInterval(this.#timer);
		this.#timer = undefined;
	}
}
export const viewClock = new ViewClock();

/** Minutes left until the view ends on its own (at least 0). */
export function minutesLeft(v: ViewSession, now = viewClock.now): number {
	return Math.max(0, Math.ceil((new Date(v.expiresAt).getTime() - now) / 60_000));
}

/** Name of the role a view shows, e.g. "Mandanten-Admin" or "Benutzerin". */
export function viewRoleLabel(v: ViewSession): string {
	if (v.kind === 'vendor') return m.rs06_role_vendor();
	if (v.kind === 'provider') return m.vb06_role_provider();
	if (v.kind === 'tenant') return m.vb06_role_tenant();
	return m.vb06_role_user();
}

/** Ends the view and loads the own view afresh (every cached list belongs to the view). */
export async function endView(to = '/'): Promise<void> {
	try {
		await call(api.DELETE('/view-sessions/current'));
	} finally {
		window.location.assign(to);
	}
}

/** The last note the vendor's support left in this view (shown in the banner). */
class VendorNotes {
	last = $state('');
	/** The note dialog of the frame (opened from the bar or the assistant's suggestion). */
	open = $state(false);
	draft = $state('');

	/** Opens the note dialog with a prepared text. */
	compose(text: string) {
		this.draft = text;
		this.open = true;
	}
}
export const vendorNotes = new VendorNotes();

/** "Notiz an Kunden": the vendor's support leaves a note for the customer (Fernsupport). */
export async function sendVendorNote(text: string): Promise<void> {
	await call(api.POST('/view-sessions/current/note', { body: { text } }));
	vendorNotes.last = text;
}

/** "noch 54 Min", "noch 5 Std.", "noch 6 Tage" (grants of the vendor last up to 7 days). */
export function leftLabel(v: ViewSession, now = viewClock.now): string {
	const min = minutesLeft(v, now);
	if (min < 120) return m.vb06_left({ minutes: min });
	if (min < 48 * 60) return m.rs06_left_hours({ n: Math.floor(min / 60) });
	return m.rs06_left_days({ n: Math.floor(min / 1440) });
}

/** "+15 Min". */
export async function extendView(): Promise<void> {
	const v = await call(api.POST('/view-sessions/current/extend'));
	if (session.me) session.me = { ...session.me, view: v };
}

let lastPage = '';
/** Records an opened page in the audit log (once per address). */
export function recordViewPage(path: string, title?: string): void {
	if (!currentView() || path === lastPage) return;
	lastPage = path;
	void api
		.POST('/view-sessions/current/events', { body: { kind: 'page', path, title } })
		.catch(() => undefined);
}

/**
 * Permissions a page needs, for "Warum sieht sie das?" (first matching prefix wins).
 * The explanation comes from the server, from the person's real roles and bindings.
 */
const PAGE_PERMS: [string, string[]][] = [
	[
		'/backups',
		['backup:read', 'backup:run', 'backup:restore', 'backup:full-export', 'backup:full-import']
	],
	['/containers', ['container:read', 'container:start', 'container:logs', 'container:exec']],
	['/stacks', ['stack:read', 'stack:write', 'stack:deploy']],
	['/hosts', ['environment:read', 'environment:manage']],
	['/images', ['image:read', 'image:manage']],
	['/networks', ['network:read', 'network:manage']],
	['/volumes', ['volume:read', 'volume:manage']],
	['/domains', ['proxy:read', 'proxy:manage', 'dns:read']],
	['/apps', ['stack:read', 'stack:write']],
	['/scans', ['scan:read', 'scan:run']],
	['/monitoring', ['monitoring:read', 'monitoring:manage']],
	['/schedules', ['job:read', 'job:manage']],
	['/jobs', ['job:read', 'job:manage']],
	['/settings/tenant/users', ['user:manage', 'role:manage']],
	['/settings/tenant/sso', ['user:manage', 'role:manage']],
	['/settings/tenant/notifications', ['notification:read', 'notification:manage']],
	['/settings/tenant/tresor', ['vault:read', 'vault:manage']],
	['/settings/tenant/audit', ['audit:read']],
	['/', ['environment:read', 'container:read', 'stack:read']]
];

export function pagePermissions(path: string): string[] {
	for (const [prefix, perms] of PAGE_PERMS) {
		if (prefix === '/' ? path === '/' : path === prefix || path.startsWith(prefix + '/'))
			return perms;
	}
	return ['environment:read', 'container:read', 'stack:read'];
}

/** Notices for the signed-in person (Eingang). */
export async function loadNotices(): Promise<UserNotice[]> {
	if (session.me?.view) return [];
	return await call(api.GET('/auth/me/notices'));
}
