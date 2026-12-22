/**
 * Einstellungen (0.6.0): one hub for everything that is configured rather than operated.
 *
 * The pages are grouped by who a setting applies to, and each group has its colour:
 *
 * - Persönlich (green): only the signed-in person.
 * - Mandant (indigo): everyone in the active tenant.
 * - Server (orange): the whole installation; only platform administrators ("Betreiber").
 *
 * A Provider group (purple) follows with sub-tenants (wave B). The same colours mark the frame
 * of a borrowed view and of remote support later, see `LEVELS`.
 */
import { m } from '#lib/i18n.ts';
import {
	cloudHosts,
	cloudOperator,
	companyLoginAdmin,
	customers,
	meCloud
} from '#lib/cloud.svelte.ts';
import { canAnywhere } from '#lib/git.ts';
import { session } from '#lib/session.svelte.ts';
import { shellData } from '#lib/shell.svelte.ts';
import { updateHint } from '#lib/sysupdate.svelte.ts';
import { isPlatformAdmin, meTenant } from '#lib/tenants.ts';

/** Who a setting applies to; `vendor` and `shop` only colour frames (remote support, shop). */
export type Level = 'me' | 'tenant' | 'provider' | 'server' | 'vendor' | 'shop';

/** Tailwind classes of a level: text, light surface, border and solid fill. */
export const LEVELS: Record<
	Level,
	{ text: string; bg: string; line: string; fill: string; top: string; bar: string; frame: string }
> = {
	me: {
		text: 'text-lv-me',
		bg: 'bg-lv-me-bg',
		line: 'border-lv-me-line',
		fill: 'bg-lv-me',
		top: 'border-t-lv-me',
		bar: 'shadow-[inset_3px_0_0_var(--color-lv-me)]',
		frame: 'border-lv-me'
	},
	tenant: {
		text: 'text-lv-tenant',
		bg: 'bg-lv-tenant-bg',
		line: 'border-lv-tenant-line',
		fill: 'bg-lv-tenant',
		top: 'border-t-lv-tenant',
		bar: 'shadow-[inset_3px_0_0_var(--color-lv-tenant)]',
		frame: 'border-lv-tenant'
	},
	provider: {
		text: 'text-lv-provider',
		bg: 'bg-lv-provider-bg',
		line: 'border-lv-provider-line',
		fill: 'bg-lv-provider',
		top: 'border-t-lv-provider',
		bar: 'shadow-[inset_3px_0_0_var(--color-lv-provider)]',
		frame: 'border-lv-provider'
	},
	server: {
		text: 'text-lv-server',
		bg: 'bg-lv-server-bg',
		line: 'border-lv-server-line',
		fill: 'bg-lv-server',
		top: 'border-t-lv-server',
		bar: 'shadow-[inset_3px_0_0_var(--color-lv-server)]',
		frame: 'border-lv-server'
	},
	vendor: {
		text: 'text-lv-vendor',
		bg: 'bg-lv-vendor-bg',
		line: 'border-lv-vendor-line',
		fill: 'bg-lv-vendor',
		top: 'border-t-lv-vendor',
		bar: 'shadow-[inset_3px_0_0_var(--color-lv-vendor)]',
		frame: 'border-lv-vendor'
	},
	shop: {
		text: 'text-lv-shop',
		bg: 'bg-lv-shop-bg',
		line: 'border-lv-shop-line',
		fill: 'bg-lv-shop',
		top: 'border-t-lv-shop',
		bar: 'shadow-[inset_3px_0_0_var(--color-lv-shop)]',
		frame: 'border-lv-shop'
	}
};

export interface SettingsItem {
	href: string;
	label: () => string;
	/** Small grey text under the label, e.g. "Passwort, 2FA, Passkeys". */
	hint?: () => string | undefined;
	/** Short marker on the right of the label row, e.g. a count or "↗" (link elsewhere). */
	aside?: () => string | undefined;
	/** Orange dot on the right, e.g. an available update. */
	dot?: () => boolean;
	visible?: () => boolean;
}

export interface SettingsGroup {
	level: Level;
	title: () => string;
	/** Who the group applies to, under the title. */
	applies: () => string;
	/** Text of the page badge ("Persönlich · Gilt für: dich"). */
	badge: () => string;
	items: SettingsItem[];
	/** Small solid badge in the head of the group ("nur Betreiber"). */
	tag?: () => string;
	/** Whether the group is shown at all (e.g. not the own settings in a borrowed view). */
	visible?: () => boolean;
}

const S = '/settings';

/** Addresses of the settings pages, for links from elsewhere. */
export const SETTINGS = {
	profile: `${S}/profile`,
	security: `${S}/security`,
	sessions: `${S}/sessions`,
	myNotifications: `${S}/my-notifications`,
	appearance: `${S}/appearance`,
	tokens: `${S}/tokens`,
	users: `${S}/tenant/users`,
	companyLogin: `${S}/tenant/sso`,
	notifications: `${S}/tenant/notifications`,
	vault: `${S}/tenant/tresor`,
	approvals: `${S}/tenant/approvals`,
	maintenance: `${S}/tenant/maintenance`,
	assistant: `${S}/tenant/assistant`,
	address: `${S}/tenant/address`,
	tenantScanning: `${S}/tenant/scanning`,
	tenantAudit: `${S}/tenant/audit`,
	tenants: `${S}/server/tenants`,
	cloud: `${S}/server/cloud`,
	cloudHosts: `${S}/server/cloud-hosts`,
	login: `${S}/server/login`,
	mail: `${S}/server/mail`,
	tls: `${S}/server/tls`,
	registries: `${S}/server/registries`,
	updates: `${S}/server/updates`,
	license: `${S}/server/license`,
	network: `${S}/server/network`,
	ai: `${S}/server/ai`,
	supportAccess: `${S}/server/support-access`,
	serverAudit: `${S}/server/audit`,
	serverBackup: `${S}/server/backup`,
	scanning: `${S}/server/scanning`,
	scanModules: `${S}/server/scan-modules`,
	tenantBackup: '/backups?tab=complete',
	subTenants: `${S}/provider/sub-tenants`,
	branding: `${S}/provider/branding`,
	providerQuotas: `${S}/provider/quotas`
} as const;

/** Name of the provider the user administers (or a provider view shows). */
export function providerName(): string {
	const t = meTenant();
	return t?.tenants?.find((x) => x.id === t.providerId)?.name ?? '';
}

/** Name of the active tenant for the group title. */
export function tenantName(): string {
	const t = meTenant();
	return t?.activeId ? t.activeName : m.ia06_tenant_all();
}

export const settingsGroups: SettingsGroup[] = [
	{
		level: 'me',
		// The operator's own settings are hidden in a borrowed view (0.6.0).
		visible: () => !session.view,
		title: m.ia06_lv_me,
		applies: m.ia06_applies_me,
		badge: () => m.ia06_badge({ level: m.ia06_lv_me(), applies: m.ia06_applies_me() }),
		items: [
			{ href: SETTINGS.profile, label: m.ia06_s_profile },
			{ href: SETTINGS.security, label: m.ia06_s_security, hint: m.ia06_s_security_hint },
			{ href: SETTINGS.sessions, label: m.ia06_s_sessions },
			{ href: SETTINGS.myNotifications, label: m.ia06_s_my_notifications },
			{ href: SETTINGS.appearance, label: m.ia06_s_appearance },
			{ href: SETTINGS.tokens, label: m.ia06_s_tokens }
		]
	},
	{
		level: 'tenant',
		title: () => m.ia06_lv_tenant_named({ name: tenantName() }),
		applies: m.ia06_applies_tenant,
		badge: () =>
			m.ia06_badge({
				level: m.ia06_lv_tenant(),
				applies: m.ia06_applies_tenant_named({ name: tenantName() })
			}),
		items: [
			{
				href: SETTINGS.users,
				label: m.ia06_s_users,
				visible: () => session.canAny(['role:manage', 'user:manage', 'token:manage'])
			},
			{
				// SSO of a CON10ER Cloud tenant; providers of the server are under Server › Anmeldung.
				href: SETTINGS.companyLogin,
				label: m.csso_nav,
				visible: companyLoginAdmin
			},
			{
				href: SETTINGS.notifications,
				label: m.ia06_s_notifications,
				hint: m.ia06_s_notifications_hint,
				visible: () => session.can('notification:read')
			},
			{ href: SETTINGS.vault, label: m.v050_title, visible: () => session.can('vault:read') },
			{
				href: SETTINGS.approvals,
				label: m.ia06_s_approvals,
				visible: () =>
					session.canAny(['assistant:use', 'assistant:manage', 'approval:manage']) ||
					canAnywhere('approval:decide')
			},
			{
				href: SETTINGS.maintenance,
				label: m.ia06_s_maintenance,
				visible: () => session.can('assistant:manage')
			},
			{
				href: SETTINGS.assistant,
				label: m.ia06_s_assistant,
				visible: () => session.canAny(['assistant:manage', 'settings:manage'])
			},
			{
				// Komplettsicherung (0.7.0): edited in one place, under Backups.
				href: SETTINGS.tenantBackup,
				label: m.fb_nav_tenant,
				aside: () => '↗',
				visible: () => canAnywhere('backup:read')
			},
			{
				// Scanner of the tenant (0.7.2): modules, scanner choice and schedule (0.9.0).
				href: SETTINGS.tenantScanning,
				label: m.sm_set_nav_tenant,
				// Stacks in CON10ER Cloud are not scanned (like the entry of the main navigation).
				visible: () => canAnywhere('scan:read') && !(shellData.environments && shellData.cloudOnly)
			},
			{
				href: SETTINGS.address,
				label: m.ia06_s_address,
				hint: m.ia06_s_address_hint,
				// Customers of CON10ER Cloud have no addresses of the server.
				visible: () => !meCloud()
			},
			{
				href: SETTINGS.tenantAudit,
				label: m.ia06_s_tenant_audit,
				visible: () => session.can('audit:read')
			}
		]
	},
	{
		level: 'provider',
		visible: () => !!meTenant()?.providerId,
		title: m.vb06_lv_provider,
		applies: m.vb06_applies_provider,
		badge: () => m.ia06_badge({ level: m.vb06_lv_provider(), applies: m.vb06_applies_provider() }),
		items: [
			{
				href: SETTINGS.subTenants,
				label: m.vb06_s_sub_tenants,
				aside: () => {
					const t = meTenant();
					const n = (t?.tenants ?? []).filter((x) => x.id !== t?.providerId).length;
					return String(n);
				}
			},
			{ href: SETTINGS.branding, label: m.vb06_s_branding },
			{ href: SETTINGS.providerQuotas, label: m.vb06_s_quotas }
		]
	},
	{
		level: 'server',
		visible: () => !session.view,
		title: m.ia06_lv_server,
		applies: m.ia06_applies_server_short,
		badge: () => m.ia06_badge({ level: m.ia06_lv_server(), applies: m.ia06_applies_server() }),
		tag: m.ia06_only_operator,
		items: [
			{
				href: SETTINGS.tenants,
				label: m.ten_nav,
				aside: () => String(meTenant()?.tenants?.length ?? ''),
				visible: isPlatformAdmin
			},
			{
				// CON10ER Cloud (0.11.0): only with CON10ER_CLOUD=on.
				href: SETTINGS.cloud,
				label: m.cloud_op_title,
				aside: () => String(customers.count ?? ''),
				visible: () => isPlatformAdmin() && cloudOperator()
			},
			{
				href: SETTINGS.cloudHosts,
				label: m.cloud_ch_title,
				aside: () => String(cloudHosts.count ?? ''),
				visible: () => isPlatformAdmin() && cloudOperator()
			},
			{
				href: SETTINGS.login,
				label: m.ia06_s_login,
				visible: () => session.can('settings:manage')
			},
			{ href: SETTINGS.mail, label: m.ia06_s_mail, visible: () => session.can('settings:manage') },
			{ href: SETTINGS.tls, label: m.ia06_s_tls, visible: () => session.can('settings:manage') },
			{
				href: SETTINGS.registries,
				label: m.scan2_registry_tab,
				visible: () => session.can('registry:manage')
			},
			{
				href: SETTINGS.updates,
				label: m.upd_tab,
				dot: () => updateHint.available,
				visible: () => session.can('system:update')
			},
			{ href: SETTINGS.license, label: m.lic_tab, visible: () => session.can('settings:manage') },
			{ href: SETTINGS.network, label: m.ia06_s_network, visible: isPlatformAdmin },
			{
				href: SETTINGS.ai,
				label: m.ia06_s_ai,
				// The connection to the model provider is the operator's (0.6.0).
				visible: () => isPlatformAdmin() && session.can('settings:manage')
			},
			{
				// Scanner modules (0.9.0): licence, prices per tenant, billing and the scanner choice.
				href: SETTINGS.scanModules,
				label: m.sm_set_nav_server,
				visible: () => isPlatformAdmin() && session.can('settings:manage')
			},
			{
				href: SETTINGS.serverBackup,
				label: m.fb_srv_title,
				visible: () => isPlatformAdmin() && session.canAny(['backup:full-export', 'backup:read'])
			},
			{ href: SETTINGS.supportAccess, label: m.ia06_s_support_access, visible: isPlatformAdmin },
			{
				href: SETTINGS.serverAudit,
				label: m.ia06_s_server_audit,
				visible: () => isPlatformAdmin() && session.can('audit:read')
			}
		]
	}
];

/** Groups with the entries the user may open; groups without any are left out. */
export function visibleSettings(): SettingsGroup[] {
	return settingsGroups
		.filter((g) => !g.visible || g.visible())
		.map((g) => ({ ...g, items: g.items.filter((i) => !i.visible || i.visible()) }))
		.filter((g) => g.items.length > 0);
}

/** Group and entry of a settings address (longest matching prefix). */
export function settingsPage(
	pathname: string
): { group: SettingsGroup; item: SettingsItem } | undefined {
	let best: { group: SettingsGroup; item: SettingsItem } | undefined;
	for (const group of settingsGroups) {
		for (const item of group.items) {
			if (pathname === item.href || pathname.startsWith(item.href + '/')) {
				if (!best || item.href.length > best.item.href.length) best = { group, item };
			}
		}
	}
	return best;
}

/** First settings page the user may open ("/settings" leads there). */
export function firstSettingsPage(): string {
	return visibleSettings()[0]?.items[0]?.href ?? SETTINGS.profile;
}

/** Whether the user may open a settings address (hidden pages are not linked either). */
export function canOpenSettingsPage(pathname: string): boolean {
	const hit = settingsPage(pathname);
	return (
		!!hit &&
		(!hit.group.visible || hit.group.visible()) &&
		(!hit.item.visible || hit.item.visible())
	);
}
