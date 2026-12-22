/** Apps of the start page of CON10ER Cloud and the names new stacks get. */
import type { AppSummary } from '#lib/apps.ts';
import { appText } from '#lib/apps.ts';
import type { StackSummary } from '#lib/api/client.ts';
import { m } from '#lib/i18n.ts';

/** What most people start with, in the order of the start page, with a text for everybody. */
const START: Record<string, () => string> = {
	immich: m.cloud_app_immich,
	nextcloud: m.cloud_app_nextcloud,
	vaultwarden: m.cloud_app_vaultwarden,
	'paperless-ngx': m.cloud_app_paperless,
	wordpress: m.cloud_app_wordpress,
	vikunja: m.cloud_app_vikunja
};

/** Texts of the catalog that speak of servers, which customers of CON10ER Cloud do not have. */
const TEXTS: Record<string, () => string> = {
	gitea: m.cloud_app_git,
	forgejo: m.cloud_app_git,
	'matrix-synapse': m.cloud_app_matrix
};

const isStart = (a: AppSummary) => a.sourceId === 'official' && a.id in START && !ownHostsOnly(a);

/** Whether the app runs on own hosts only, not in CON10ER Cloud. */
export function ownHostsOnly(a: Pick<AppSummary, 'cloud'>): boolean {
	return a.cloud?.supported === false;
}

/** Short text of an app: the one for the start page or the one of the template. */
export function shortAppText(a: AppSummary): string {
	const own = isStart(a) ? START[a.id] : a.sourceId === 'official' ? TEXTS[a.id] : undefined;
	return own?.() || appText(a.description);
}

/** "Paperless-ngx" → "Paperless" */
export function shortAppName(a: Pick<AppSummary, 'name'>): string {
	return a.name.replace(/-ngx$/i, '');
}

/** The apps of the start page; the first ones of the catalog when none of them exists. */
export function startApps(apps: AppSummary[]): AppSummary[] {
	const ids = Object.keys(START);
	const own = apps.filter(isStart).sort((a, b) => ids.indexOf(a.id) - ids.indexOf(b.id));
	return own.length ? own : apps.filter((a) => !ownHostsOnly(a)).slice(0, 6);
}

/** The apps of the start page first, the others in the order of the catalog. */
export function startAppsFirst(apps: AppSummary[]): AppSummary[] {
	const ids = Object.keys(START);
	const rank = (a: AppSummary) =>
		isStart(a) ? ids.indexOf(a.id) : ids.length + (ownHostsOnly(a) ? 1 : 0);
	return [...apps].sort((a, b) => rank(a) - rank(b));
}

/** Names of the start page that also read well as an address; else the one of the template. */
const NAMES: Record<string, string> = {
	vaultwarden: 'tresor',
	'paperless-ngx': 'papier',
	vikunja: 'aufgaben'
};

/** Name (and first part of the address) a stack of this app gets in CON10ER Cloud. */
export function cloudStackName(a: AppSummary, fallback: string): string {
	return (isStart(a) && NAMES[a.id]) || fallback;
}

/** `fotos`, or `fotos-2` when a stack is already called that. */
export function freeName(wanted: string, stacks: Pick<StackSummary, 'name'>[]): string {
	const taken = new Set(stacks.map((s) => s.name));
	if (!taken.has(wanted)) return wanted;
	let n = 2;
	while (taken.has(`${wanted}-${n}`)) n++;
	return `${wanted}-${n}`;
}

/** First part of an address from a stack name. */
export function addressLabel(name: string): string {
	return name
		.toLowerCase()
		.replace(/[^a-z0-9-]+/g, '-')
		.replace(/^-+|-+$/g, '');
}
