/**
 * Hilfe & Support (0.6.0): tabs, the contact address and who may build a support bundle.
 */
import { meCloud } from '#lib/cloud.svelte.ts';
import { m } from '#lib/i18n.ts';
import { session } from '#lib/session.svelte.ts';
import { isPlatformAdmin } from '#lib/tenants.ts';
import { supportInbox } from '#lib/supportinbox.svelte.ts';
import { canSupportInbox } from '#lib/supportrequests.ts';

/** Where people reach the vendor (no phone: e-mail only). */
export const SUPPORT_EMAIL = 'hello@con10er.com';
export const VENDOR_SITE = 'con10er.com';

export interface HelpTab {
	href: string;
	label: () => string;
	/** Further prefixes that open the tab (the handbook keeps its own addresses). */
	match?: string[];
	visible?: () => boolean;
	/** Number shown next to the label (new requests in the Support-Eingang). */
	badge?: () => number;
}

/** Support bundles are for the operator; the server checks again. */
export const canBundle = isPlatformAdmin;

/**
 * Fernsupport: operators, and tenant administrators when the operator allows it (the page then
 * says whether it is allowed). Never inside a borrowed view.
 */
export const canRemote = (): boolean =>
	!session.view && (isPlatformAdmin() || session.can('user:manage'));

export const helpTabs: HelpTab[] = [
	{ href: '/help', label: m.ia06_help_tab_overview },
	{ href: '/handbook', label: m.hb_nav },
	{ href: '/help/status', label: m.ia06_help_tab_status, visible: () => !meCloud() },
	{ href: '/help/package', label: m.ia06_help_tab_package, visible: canBundle },
	{ href: '/help/requests', label: m.sr06_tab_requests, visible: () => !session.view },
	{
		href: '/help/inbox',
		label: m.sr06_tab_inbox,
		visible: canSupportInbox,
		badge: () => supportInbox.fresh
	},
	{ href: '/help/contact', label: m.ia06_help_tab_contact },
	{ href: '/help/remote', label: m.ia06_remote, visible: canRemote },
	{ href: '/help/about', label: m.ia06_help_tab_about }
];

/** Tab of an address ("/help" only for itself, the others with their sub-pages). */
export function helpTabOf(pathname: string): HelpTab | undefined {
	return helpTabs.find((t) =>
		t.href === '/help'
			? pathname === '/help'
			: [t.href, ...(t.match ?? [])].some((h) => pathname === h || pathname.startsWith(h + '/'))
	);
}

/** "3 Tage", "5 Std.", "12 Min." since a moment. */
export function uptimeText(since: string, now = Date.now()): string {
	const min = Math.max(0, Math.floor((now - new Date(since).getTime()) / 60000));
	if (min >= 2 * 24 * 60) return m.ia06_uptime_days({ count: Math.floor(min / (24 * 60)) });
	if (min >= 120) return m.ia06_uptime_hours({ count: Math.floor(min / 60) });
	return min === 1 ? m.ia06_uptime_minute_one() : m.ia06_uptime_minutes({ count: min });
}
