/**
 * Komplettsicherung (0.7.0): a tenant, a part of it or the whole server in one encrypted
 * .c10backup file, and the import with preview. Types come from the generated API schema;
 * helpers format files, plans and reports.
 */
import type { components } from './api/schema';
import { meCloud } from '#lib/cloud.svelte.ts';
import { formatBytes, formatNumber, getLocale, m } from '#lib/i18n.ts';

type Schemas = components['schemas'];
export type FullBackupOverview = Schemas['FullBackupOverview'];
export type FullBackupFile = Schemas['FullBackupFile'];
export type FullBackupKey = Schemas['FullBackupKey'];
export type FullBackupSchedule = Schemas['FullBackupSchedule'];
export type FullBackupScheduleRequest = Schemas['FullBackupScheduleRequest'];
export type FullBackupCreateRequest = Schemas['FullBackupCreateRequest'];
export type FullBackupEstimate = Schemas['FullBackupEstimate'];
export type FullBackupVolumeInfo = Schemas['FullBackupVolumeInfo'];
export type FullBackupSelection = Schemas['FullBackupSelection'];
export type FullBackupDependency = Schemas['FullBackupDependency'];
export type FullBackupImport = Schemas['FullBackupImport'];
export type FullBackupPlan = Schemas['FullBackupPlan'];
export type FullBackupPlanItem = Schemas['FullBackupPlanItem'];
export type FullBackupPlanVolume = Schemas['FullBackupPlanVolume'];
export type FullBackupPlanSettings = Schemas['FullBackupPlanSettings'];
export type FullBackupPlanSummary = Schemas['FullBackupPlanSummary'];
export type FullBackupHead = Schemas['FullBackupHead'];
export type FullBackupTenantStatus = Schemas['FullBackupTenantStatus'];
export type FullBackupTestRestore = Schemas['FullBackupTestRestore'];
export type FullBackupCheck = Schemas['FullBackupCheck'];

export type Scope = 'tenant' | 'server';
export type Resolution = {
	choice: 'file' | 'keep' | 'rename' | 'skip' | 'overwrite';
	value?: string;
};

/** Largest file the browser uploads (the server refuses more). */
export const MAX_UPLOAD = 5 * 1024 ** 3;

/** Short form of a checksum: "a41f…9c07". */
export function shortSum(s: string | undefined | null): string {
	if (!s || s.length < 12) return s ?? '';
	return `${s.slice(0, 4)}…${s.slice(-4)}`;
}

const tag = () => (getLocale() === 'en' ? 'en-GB' : 'de-DE');

function sameDay(a: Date, b: Date) {
	return (
		a.getFullYear() === b.getFullYear() &&
		a.getMonth() === b.getMonth() &&
		a.getDate() === b.getDate()
	);
}

/** "heute, 18.12. · 03:00", "gestern, 17.12. · 16:12", "Mi, 16.12. · 10:47". */
export function fileWhen(value: string | undefined | null): string {
	if (!value) return '–';
	const d = new Date(value);
	if (Number.isNaN(d.getTime())) return '–';
	const time = new Intl.DateTimeFormat(tag(), { hour: '2-digit', minute: '2-digit' }).format(d);
	const date = new Intl.DateTimeFormat(tag(), { day: '2-digit', month: '2-digit' }).format(d);
	const now = new Date();
	if (sameDay(d, now)) return m.fb_when_today({ date, time });
	if (sameDay(d, new Date(now.getTime() - 86_400_000))) return m.fb_when_yesterday({ date, time });
	const day = new Intl.DateTimeFormat(tag(), { weekday: 'short' }).format(d);
	return m.fb_when_day({ day, date, time });
}

/** "heute 03:00", "morgen 03:00", "So, 13.12." for the key figures. */
export function dayTime(value: string | undefined | null, withTime = true): string {
	if (!value) return '–';
	const d = new Date(value);
	if (Number.isNaN(d.getTime())) return '–';
	const time = new Intl.DateTimeFormat(tag(), { hour: '2-digit', minute: '2-digit' }).format(d);
	const now = new Date();
	if (sameDay(d, now)) return withTime ? m.fb_today_time({ time }) : m.fb_today();
	if (sameDay(d, new Date(now.getTime() + 86_400_000)))
		return withTime ? m.fb_tomorrow_time({ time }) : m.fb_tomorrow();
	if (sameDay(d, new Date(now.getTime() - 86_400_000)))
		return withTime ? m.fb_yesterday_time({ time }) : m.fb_yesterday();
	const day = new Intl.DateTimeFormat(tag(), { weekday: 'short' }).format(d);
	const date = new Intl.DateTimeFormat(tag(), { day: '2-digit', month: '2-digit' }).format(d);
	return withTime ? `${day}, ${date} · ${time}` : `${day}, ${date}`;
}

/** Seconds as "41 Sek.", "2 Min. 10 Sek.". */
export function shortDuration(ms: number | undefined | null): string {
	if (ms == null) return '–';
	const s = Math.max(0, Math.round(ms / 1000));
	if (s < 60) return m.fb_dur_s({ s });
	const min = Math.floor(s / 60);
	const rest = s % 60;
	return rest ? m.fb_dur_ms({ min, s: rest }) : m.fb_dur_m({ min });
}

/** Seconds as "0:04", "1:52" for steps. */
export function clock(ms: number | undefined | null): string {
	const s = Math.max(0, Math.round((ms ?? 0) / 1000));
	return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}`;
}

export function bytes(n: number | undefined | null): string {
	return formatBytes(n ?? undefined);
}

/** Scope of a file in words: "Ganzer Mandant", "Teil: Stack gitea", "Server". */
export function fileScope(f: FullBackupFile): string {
	switch (f.kind) {
		case 'partial':
			return f.summary.description || m.fb_scope_partial();
		case 'server':
			return m.fb_scope_server({ n: f.summary.tenants ?? 0 });
		default:
			return m.fb_scope_tenant();
	}
}

/** Data of a file in words: "Daten bleiben im Ziel", "mit Daten · 6 Volumes". */
export function fileData(f: FullBackupFile): string {
	if (f.withData) return m.fb_data_with({ n: f.summary.volumes });
	return m.fb_data_refs();
}

export type Tone = 'ok' | 'warn' | 'error' | 'neutral' | 'info';

/** State of a file for the "Prüfung" column. */
export function fileCheck(f: FullBackupFile): { label: string; tone: Tone } {
	if (f.status === 'running') return { label: m.fb_check_running(), tone: 'info' };
	if (f.status === 'failed') {
		const unreachable = /ziel|target|repository|erreich|connect|timeout/i.test(f.error ?? '');
		return { label: unreachable ? m.fb_check_unreachable() : m.fb_check_failed(), tone: 'error' };
	}
	if (f.status === 'expired') return { label: m.fb_check_expired(), tone: 'neutral' };
	if (!f.onTarget) return { label: m.fb_check_not_on_target(), tone: 'neutral' };
	if (f.checkStatus === 'failed') return { label: m.fb_check_damaged(), tone: 'error' };
	return { label: m.fb_check_ok(), tone: 'ok' };
}

/** Chip classes per tone (no dot, as in the mockups). */
export const chipClass: Record<Tone, string> = {
	ok: 'bg-chip-ok text-success-ink',
	warn: 'bg-chip-warn text-warning-ink',
	error: 'bg-chip-error text-danger-ink',
	neutral: 'bg-chip-neutral text-ink-muted',
	info: 'bg-select text-brand-blue'
};

/** Categories of a file, in the order of the preview. */
export const CATEGORIES = [
	'stacks',
	'domains',
	'vault',
	'users',
	'notifications',
	'monitoring',
	'schedules',
	'backup',
	'settings'
] as const;
export type Category = (typeof CATEGORIES)[number];

export function categoryLabel(c: string): string {
	switch (c) {
		case 'stacks':
			return m.fb_cat_stacks();
		case 'domains':
			return m.fb_cat_domains();
		case 'vault':
			return m.fb_cat_vault();
		case 'users':
			return m.fb_cat_users();
		case 'notifications':
			return m.fb_cat_notifications();
		case 'monitoring':
			return m.fb_cat_monitoring();
		case 'schedules':
			return m.fb_cat_schedules();
		case 'backup':
			return m.fb_cat_backup();
		case 'settings':
			return m.fb_cat_settings();
		case 'audit':
			return m.fb_cat_audit();
		case 'data':
			return m.fb_cat_data();
	}
	return c;
}

/** Counts of "Was steckt drin?" from the content counts (category.table → n). */
export function contentRows(counts: Record<string, number>) {
	const n = (k: string) => counts[k] ?? 0;
	return [
		{
			id: 'stacks',
			label: m.fb_cat_stacks(),
			hint: m.fb_in_stacks_hint(),
			value: `${n('stacks.stacks')}`
		},
		{
			id: 'domains',
			label: m.fb_cat_domains(),
			hint: m.fb_in_domains_hint(),
			value: `${n('domains.proxy_routes')}`
		},
		{
			id: 'vault',
			label: m.fb_cat_vault(),
			hint: m.fb_in_vault_hint(),
			value: `${n('vault.vault_entries')}`
		},
		{
			id: 'users',
			label: m.fb_cat_users(),
			hint: m.fb_in_users_hint(),
			value: `${n('users.users')} · ${n('users.roles')} · ${n('users.user_groups')}`
		},
		{
			id: 'notifications',
			label: m.fb_cat_notifications(),
			hint: m.fb_in_notifications_hint(),
			value: `${n('notifications.notification_channels')} · ${n('notifications.notification_rules')}`
		},
		{
			id: 'schedules',
			label: m.fb_cat_schedules(),
			hint: '',
			value: `${n('schedules.schedules')}`
		},
		{
			id: 'backup',
			label: m.fb_cat_backup(),
			hint: m.fb_in_backup_hint(),
			value: `${n('backup.backup_policies')} · ${n('backup.backup_repositories')}`
		},
		{
			id: 'apps',
			label: m.fb_in_apps(),
			hint: m.fb_in_apps_hint(),
			value: `${n('settings.app_catalog_sources')}`
		},
		{
			id: 'settings',
			label: m.fb_in_assistant(),
			hint: m.fb_in_assistant_hint(),
			value: `${n('settings.maintenance_windows')}`
		},
		{
			id: 'monitoring',
			label: m.fb_cat_monitoring(),
			hint: m.fb_in_monitoring_hint(),
			value: `${n('monitoring.alert_rules') + n('monitoring.uptime_checks')}`
		}
	];
}

/** Action of a preview item as chip. */
export function actionChip(action: string): { label: string; tone: Tone } {
	switch (action) {
		case 'new':
			return { label: m.fb_act_new(), tone: 'ok' };
		case 'replace':
			return { label: m.fb_act_replace(), tone: 'info' };
		case 'same':
			return { label: m.fb_act_same(), tone: 'neutral' };
		case 'conflict':
			return { label: m.fb_act_conflict(), tone: 'warn' };
		case 'copy':
			return { label: m.fb_act_copy(), tone: 'ok' };
		case 'delete':
			return { label: m.fb_act_delete(), tone: 'error' };
		case 'keep':
			return { label: m.fb_act_keep(), tone: 'neutral' };
		case 'overwrite':
			return { label: m.fb_act_overwrite(), tone: 'info' };
		default:
			return { label: m.fb_act_skip(), tone: 'neutral' };
	}
}

/** Detail text of a preview item; never a secret value. */
export function itemDetail(it: FullBackupPlanItem): string {
	const d = (it.detail ?? {}) as Record<string, unknown>;
	const parts: string[] = [];
	const num = (k: string) => (typeof d[k] === 'number' ? (d[k] as number) : 0);
	switch (it.reason) {
		case 'own_account':
			return m.fb_reason_own_account();
		case 'env_unmapped':
			return m.fb_reason_env_unmapped();
		case 'taken':
			return meCloud() ? m.cloud_fb_reason_taken() : m.fb_reason_taken();
		case 'cloud_not_supported':
			return m.fb_reason_cloud();
		case 'kept':
			return m.fb_reason_kept();
		case 'exists':
			return m.fb_reason_exists();
		case 'no_copy':
			return m.fb_reason_no_copy();
	}
	if (it.table === 'stacks') {
		if (it.action === 'new') {
			const vols = (d.volumes as string[] | undefined)?.length ?? 0;
			parts.push(m.fb_det_missing_here());
			if (d.env) parts.push(m.fb_det_host({ host: String(d.env) }));
			if (vols) parts.push(m.fb_det_volumes({ n: vols }));
		} else {
			if (num('composeLines')) parts.push(m.fb_det_compose({ n: num('composeLines') }));
			if (num('envValues')) parts.push(m.fb_det_env({ n: num('envValues') }));
			if (num('secretsChanged')) parts.push(m.fb_det_secrets_changed({ n: num('secretsChanged') }));
			if (num('secretsNew')) parts.push(m.fb_det_secrets_new({ n: num('secretsNew') }));
			if (num('secretsSame')) parts.push(m.fb_det_secrets_same({ n: num('secretsSame') }));
		}
	} else if (it.table === 'proxy_routes' && d.target) {
		parts.push(`→ ${d.target}`);
		if (it.action === 'new') parts.push(m.fb_det_cert_new());
	} else if (it.table === 'vault_entries' || d.secretsDiffer != null) {
		if (it.action === 'new') parts.push(m.fb_det_vault_new());
		else if (d.secretsDiffer === true) parts.push(m.fb_det_secret_differs());
		else if (d.secretsDiffer === false) parts.push(m.fb_det_secret_same());
	} else if (it.table === 'users' && it.action === 'new') {
		parts.push(m.fb_det_user_new());
	} else if (it.table === 'roles' && it.action === 'replace') {
		parts.push(m.fb_det_perms({ file: num('permsFile'), here: num('permsHere') }));
	}
	if (it.newName) parts.push(m.fb_det_new_name({ name: it.newName }));
	const changed = (d.changed as string[] | undefined) ?? [];
	if (!parts.length && changed.length && it.action === 'replace')
		parts.push(
			m.fb_det_changed({
				fields: changed.slice(0, 4).join(', ') + (changed.length > 4 ? ' …' : '')
			})
		);
	return parts.join(' · ');
}

/** Name of an item kind. */
export function kindName(kind: string): string {
	const k: Record<string, () => string> = {
		stack: m.fb_kind_stack,
		route: m.fb_kind_route,
		vault: m.fb_kind_vault,
		user: m.fb_kind_user,
		role: m.fb_kind_role,
		group: m.fb_kind_group,
		binding: m.fb_kind_binding,
		channel: m.fb_kind_channel,
		schedule: m.fb_kind_schedule,
		policy: m.fb_kind_policy,
		target: m.fb_kind_target,
		setting: m.fb_kind_setting,
		maintenance: m.fb_kind_maintenance,
		approval: m.fb_kind_approval,
		appsource: m.fb_kind_appsource,
		alert: m.fb_kind_alert,
		uptime: m.fb_kind_uptime,
		statuspage: m.fb_kind_statuspage,
		zone: m.fb_kind_zone,
		wildcard: m.fb_kind_wildcard,
		routeuser: m.fb_kind_routeuser,
		network: m.fb_kind_network
	};
	return k[kind]?.() ?? kind;
}

/** Summary counts of a category in the preview. */
export function categoryCounts(items: FullBackupPlanItem[]) {
	const c = { new: 0, replace: 0, same: 0, conflict: 0, skip: 0, delete: 0, copy: 0, keep: 0 };
	for (const it of items) {
		const a = it.action as keyof typeof c;
		if (a in c) c[a]++;
	}
	return c;
}

/** Strength of a passphrase in five steps. */
export function passphraseStrength(p: string): { score: number; words: number } {
	const words = p
		.trim()
		.split(/[\s-]+/)
		.filter(Boolean).length;
	let score = 0;
	if (p.length >= 12) score++;
	if (p.length >= 20) score++;
	if (p.length >= 28) score++;
	if (words >= 4 || /[^a-zA-Z\s]/.test(p)) score++;
	if (words >= 6 || p.length >= 36) score++;
	return { score: Math.min(5, score), words };
}

/** Words for passphrase suggestions (generated in the browser). */
const WORDS = (
	'apfel bach berg birke blatt boot brief brot brunnen buch burg dach dampf decke deich dorf draht ' +
	'eiche eimer eis ente erde fahne feder feld fels fenster ferne fisch flamme floss fluss fohlen garten ' +
	'gipfel glas glocke gras hafen hagel hammer hecke heide himmel hof holz honig horn hut insel jacke ' +
	'kahn kamm kanne kante karte kerze kessel kiesel kirsche klee knopf koffer korb kran kreide krug kugel ' +
	'lampe land laterne leiter linde lupe mantel markt mauer meer milch moos mond mühle nebel nest netz ' +
	'nuss ofen ozean palme papier pfad pfeil pinsel platz pumpe quelle rabe rad regen riegel ring rose ' +
	'sack saft salz sand schal schiff schirm schnee schrank see segel seil sieb sonne spiegel stein stern ' +
	'stiefel strand strom stuhl sturm tafel tal tanne teich teller tinte tisch topf tor treppe tropfen ' +
	'turm ufer uhr ulme vogel wagen wald wand wasser welle wiese wind winter wolke zaun ziegel zweig'
).split(' ');

/** Six random words, e.g. "korb-nebel-stein-ufer-linde-kran". */
export function suggestPassphrase(): string {
	const out: string[] = [];
	const buf = new Uint32Array(6);
	crypto.getRandomValues(buf);
	for (const v of buf) out.push(WORDS[v % WORDS.length]!);
	return out.join('-');
}

/** Weekday names, Sunday first (matches the API's 0 = Sunday). */
export function weekdayNames(): string[] {
	const base = new Date(Date.UTC(2026, 0, 4)); // a Sunday
	return Array.from({ length: 7 }, (_, i) =>
		new Intl.DateTimeFormat(tag(), { weekday: 'long', timeZone: 'UTC' }).format(
			new Date(base.getTime() + i * 86_400_000)
		)
	);
}

export function number(n: number): string {
	return formatNumber(n);
}

/**
 * Uploads a file with progress (fetch has no upload progress). Resolves with the
 * upload ID.
 */
export function uploadFile(
	url: string,
	file: File,
	headers: Record<string, string>,
	onProgress: (fraction: number) => void
): { promise: Promise<{ uploadId: string; name: string; size: number }>; abort: () => void } {
	const xhr = new XMLHttpRequest();
	const promise = new Promise<{ uploadId: string; name: string; size: number }>(
		(resolve, reject) => {
			xhr.open('POST', url);
			xhr.withCredentials = true;
			xhr.setRequestHeader('Content-Type', 'application/octet-stream');
			xhr.setRequestHeader('X-File-Name', file.name);
			for (const [k, v] of Object.entries(headers)) xhr.setRequestHeader(k, v);
			xhr.upload.onprogress = (e) => {
				if (e.lengthComputable) onProgress(e.loaded / e.total);
			};
			xhr.onload = () => {
				let body: { uploadId?: string; name?: string; size?: number; message?: string } = {};
				try {
					body = JSON.parse(xhr.responseText);
				} catch {
					/* not JSON */
				}
				if (xhr.status === 201 && body.uploadId)
					resolve(body as { uploadId: string; name: string; size: number });
				else reject(new Error(body.message || `HTTP ${xhr.status}`));
			};
			xhr.onerror = () => reject(new Error(m.fb_upload_failed()));
			xhr.onabort = () => reject(new Error(m.fb_upload_aborted()));
			xhr.send(file);
		}
	);
	return { promise, abort: () => xhr.abort() };
}
