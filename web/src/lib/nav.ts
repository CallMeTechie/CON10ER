/**
 * Navigation of the app shell.
 *
 * The upper block of the sidebar follows the runtime of the environment chosen in the
 * switcher (`navForRuntime`): Docker, Podman, Docker-TCP and "Alle Umgebungen" show the
 * Docker set, a Swarm environment the Swarm set, a Kubernetes cluster the Kubernetes set.
 * The lower blocks (`secondaryNav`, and `adminNav` under "Verwaltung") never change; entries
 * marked `dockerOnly` are dimmed with "nur Docker" outside the Docker set. Personal pages
 * (Mein Konto, Kontosicherheit) open from the user menu at the bottom of the sidebar.
 *
 * Adding a runtime's pages: fill its array (e.g. `kubernetesNav`) with complete entries,
 * Dashboard and Hosts included, in the order of the sidebar, and give it a landing page in
 * `RUNTIME_HOME`. An empty set falls back to the Docker set, so a runtime can ship its
 * pages later.
 */
import {
	Activity,
	Archive,
	Bell,
	BookText,
	Building2,
	Box,
	Clock,
	ClipboardCheck,
	Database,
	FileText,
	Globe,
	KeyRound,
	Vault,
	LayoutGrid,
	Layers,
	LayoutDashboard,
	ListChecks,
	MonitorSmartphone,
	Server,
	Settings,
	ShieldCheck,
	UserRound,
	Users
} from '@lucide/svelte';
import AppsIcon from '#lib/components/icons/AppsIcon.svelte';
import ConfigIcon from '#lib/components/icons/ConfigIcon.svelte';
import ContainerIcon from '#lib/components/icons/ContainerIcon.svelte';
import NetworkIcon from '#lib/components/icons/NetworkIcon.svelte';
import NodesIcon from '#lib/components/icons/NodesIcon.svelte';
import PodIcon from '#lib/components/icons/PodIcon.svelte';
import WorkloadsIcon from '#lib/components/icons/WorkloadsIcon.svelte';
import type { Component } from 'svelte';
import { m } from '#lib/i18n.ts';
import { approvalSummary } from '#lib/approvals.svelte.ts';
import { canAnywhere } from '#lib/git.ts';
import { kubeNav } from '#lib/kubernetes-nav.svelte.ts';
import { session, type Permission } from '#lib/session.svelte.ts';
import { environmentSelection, shellData } from '#lib/shell.svelte.ts';
import { updateHint } from '#lib/sysupdate.svelte.ts';
import { isPlatformAdmin, meTenant } from '#lib/tenants.ts';

export interface NavItem {
	label: () => string;
	href: string;
	icon: Component<{ class?: string; strokeWidth?: number }>;
	/** Muted number after the label, e.g. how many containers there are. */
	count?: () => number | undefined;
	/** Tooltip of the number, e.g. what it leaves out. */
	countTitle?: () => string | undefined;
	/** Red badge after the label, e.g. critical vulnerabilities; hidden at 0. */
	alert?: () => number | undefined;
	/** Accessible text of the badge. */
	alertLabel?: (count: number) => string;
	/** Milestone that delivers the page; undefined means available now. */
	milestone?: string;
	/** Hidden for users without this permission. */
	permission?: Permission;
	/** Hidden for users without any of these permissions. */
	anyPermission?: Permission[];
	/** Hidden for users without this permission globally or for at least one environment. */
	envPermission?: Permission;
	/** Hidden unless this returns true (checked in addition to the fields above). */
	visible?: () => boolean;
	/** Keyboard shortcut shown after the label. */
	kbd?: string;
	/** Small orange dot after the label, e.g. an available update. */
	dot?: () => boolean;
	/** Accessible text of the dot. */
	dotLabel?: () => string;
	/** Colour of the dot: orange (default) or red, e.g. a firing alert. */
	dotTone?: 'warning' | 'danger';
	/** Only for Docker and Podman: dimmed with "nur Docker" in the Swarm and Kubernetes sets. */
	dockerOnly?: boolean;
}

/** Runtime families with their own sidebar set. Podman and Docker-TCP use the Docker set. */
export type NavRuntime = 'docker' | 'swarm' | 'kubernetes';

const dashboard: NavItem = { label: m.nav_dashboard, href: '/', icon: LayoutDashboard };
/** Domains, GateControl with the gateways, certificates and DNS zones (M25-M29): in the Docker and Swarm sets, not in Kubernetes. */
const domains: NavItem = {
	label: m.px_nav,
	href: '/domains',
	icon: Globe,
	visible: () => canAnywhere('proxy:read') || session.can('dns:read'),
	count: () => shellData.counts.domains
};
const hosts: NavItem = {
	label: m.nav_hosts,
	href: '/hosts',
	icon: Server,
	permission: 'environment:read',
	count: () => shellData.counts.hosts
};

/** Docker, Podman, Docker-TCP and "Alle Umgebungen". */
export const primaryNav: NavItem[] = [
	dashboard,
	{
		label: m.nav_containers,
		href: '/containers',
		icon: ContainerIcon,
		permission: 'container:read',
		count: () => shellData.counts.containers
	},
	{
		label: m.nav_stacks,
		href: '/stacks',
		icon: Layers,
		permission: 'stack:read',
		count: () => shellData.counts.stacks,
		countTitle: () => {
			const n = shellData.counts.unmanagedStacks ?? 0;
			return n ? m.v041_nav_stacks_title({ count: n }) : undefined;
		}
	},
	hosts,
	{ label: m.nav_images, href: '/images', icon: Box, permission: 'image:read' },
	{ label: m.nav_networks, href: '/networks', icon: NetworkIcon, permission: 'network:read' },
	{ label: m.nav_volumes, href: '/volumes', icon: Database, permission: 'volume:read' },
	domains,
	/** App templates (M33): fertige Stacks aus dem signierten Katalog und eigenen Katalogen. */
	{ label: m.app_nav, href: '/apps', icon: AppsIcon, envPermission: 'stack:read' }
];

/** A Docker Swarm environment (M21). */
export const swarmNav: NavItem[] = [
	dashboard,
	{
		label: m.swarm_nav_services,
		href: '/swarm/services',
		icon: LayoutGrid,
		envPermission: 'swarm:read',
		count: () => shellData.swarmCounts.services
	},
	{
		label: m.nav_stacks,
		href: '/swarm/stacks',
		icon: Layers,
		envPermission: 'swarm:read',
		count: () => shellData.swarmCounts.stacks
	},
	{
		label: m.swarm_nav_nodes,
		href: '/swarm/nodes',
		icon: NodesIcon,
		envPermission: 'swarm:read',
		count: () => shellData.swarmCounts.nodes
	},
	hosts,
	{
		label: m.nav_networks,
		href: '/swarm/networks',
		icon: NetworkIcon,
		envPermission: 'network:read'
	},
	{
		label: m.swarm_nav_configs,
		href: '/swarm/configs',
		icon: FileText,
		envPermission: 'swarm:read'
	},
	domains
];

/**
 * A Kubernetes cluster (M22): Dashboard, Workloads, Pods, Services & Ingress, ConfigMaps &
 * Secrets, Nodes, Hosts. The counters come from the cluster overview (`kubeNav`).
 */
export const kubernetesNav: NavItem[] = [
	dashboard,
	{
		label: m.k8s_nav_workloads,
		href: '/kubernetes/workloads',
		icon: WorkloadsIcon,
		envPermission: 'container:read',
		count: () => kubeNav.count((o) => o.workloads)
	},
	{
		label: m.k8s_nav_pods,
		href: '/kubernetes/pods',
		icon: PodIcon,
		envPermission: 'container:read',
		count: () => kubeNav.count((o) => o.pods)
	},
	{
		label: m.k8s_nav_services,
		href: '/kubernetes/services',
		icon: NetworkIcon,
		envPermission: 'container:read'
	},
	{
		label: m.k8s_nav_config,
		href: '/kubernetes/config',
		icon: ConfigIcon,
		envPermission: 'container:read'
	},
	{
		label: m.k8s_nav_nodes,
		href: '/kubernetes/nodes',
		icon: NodesIcon,
		envPermission: 'container:read',
		count: () => kubeNav.count((o) => o.nodes)
	},
	hosts
];

const RUNTIME_NAV: Record<NavRuntime, NavItem[]> = {
	docker: primaryNav,
	swarm: swarmNav,
	kubernetes: kubernetesNav
};

/** Landing page of a runtime's set, opened when the switcher leaves a page of another set. */
export const RUNTIME_HOME: Record<NavRuntime, string> = {
	docker: '/containers',
	swarm: '/swarm/services',
	kubernetes: '/kubernetes/workloads'
};

/** Runtime family of an environment's runtime ("docker" for Docker, Podman and unknown). */
export function navRuntimeOf(runtime: string | undefined): NavRuntime {
	return runtime === 'swarm' || runtime === 'kubernetes' ? runtime : 'docker';
}

/** Runtime family of the environment chosen in the switcher ("docker" for all environments). */
export function currentNavRuntime(): NavRuntime {
	const id = environmentSelection.id;
	if (!id) return 'docker';
	return navRuntimeOf(shellData.environments?.find((e) => e.id === id)?.runtime);
}

/** Upper sidebar block for a runtime family; an empty set falls back to Docker. */
export function navForRuntime(runtime: NavRuntime): NavItem[] {
	const items = RUNTIME_NAV[runtime];
	return items.length ? items : primaryNav;
}

/** Whether `pathname` belongs to a page of the set (the dashboard counts only for "/"). */
export function inNavSet(items: NavItem[], pathname: string): boolean {
	return items.some((i) =>
		i.href === '/' ? pathname === '/' : pathname === i.href || pathname.startsWith(i.href + '/')
	);
}

/** Whether the user may open Einstellungen: it holds server settings only (0.4.3). */
export function canOpenSettings(): boolean {
	return (
		session.canAny(['settings:manage', 'assistant:manage', 'registry:manage', 'system:update']) ||
		isPlatformAdmin()
	);
}

// Lower block, operations of the tenant. The AI assistant has its own status card at the
// bottom of the sidebar; personal pages (Mein Konto, Kontosicherheit) are in the user menu.
export const secondaryNav: NavItem[] = [
	{
		label: m.nav_backups,
		href: '/backups',
		icon: Archive,
		permission: 'backup:read',
		dockerOnly: true
	},
	{
		label: m.scans_nav,
		href: '/scans',
		icon: ShieldCheck,
		envPermission: 'scan:read',
		dockerOnly: true,
		alert: () => shellData.counts.critical,
		alertLabel: (count) => m.shell_critical_badge({ count })
	},
	// Monitoring (M32): history needs environment:read, uptime and alerts monitoring:read.
	{
		label: m.mon_nav,
		href: '/monitoring',
		icon: Activity,
		visible: () => session.can('monitoring:read') || canAnywhere('environment:read'),
		dot: () => (shellData.firingAlerts ?? 0) > 0,
		dotLabel: () => m.mon_nav_firing({ count: shellData.firingAlerts ?? 0 }),
		dotTone: 'danger'
	},
	{ label: m.nav_schedules, href: '/schedules', icon: Clock, envPermission: 'job:read' },
	{ label: m.jobs_nav, href: '/jobs', icon: ListChecks, envPermission: 'job:read' },
	{
		label: m.approval_nav,
		href: '/approvals',
		icon: ClipboardCheck,
		visible: () =>
			session.canAny(['assistant:use', 'assistant:manage', 'approval:manage']) ||
			canAnywhere('approval:decide'),
		count: () => approvalSummary.summary?.pendingForMe || undefined,
		countTitle: () => m.shell_bell_label({ count: approvalSummary.summary?.pendingForMe ?? 0 })
	},
	{ label: m.notify_nav, href: '/notifications', icon: Bell, permission: 'notification:read' },
	// Tresor (0.5.0): credentials of the tenant, Git and registry credentials included.
	{
		label: m.v050_title,
		href: '/tresor',
		icon: Vault,
		permission: 'vault:read',
		dot: () => (shellData.vaultAttention ?? 0) > 0,
		dotLabel: () =>
			shellData.vaultAttention === 1
				? m.fx050_nav_dot_one()
				: m.v050_nav_dot({ count: shellData.vaultAttention ?? 0 })
	},
	{ label: m.hb_nav, href: '/handbook', icon: BookText, kbd: '?' }
];

/** Lowest block under "Verwaltung": users and rights, audit, tenants, server settings. */
export const adminNav: NavItem[] = [
	{
		label: m.nav_access,
		href: '/access',
		icon: Users,
		anyPermission: ['role:manage', 'user:manage', 'token:manage']
	},
	{ label: m.nav_audit, href: '/audit', icon: FileText, permission: 'audit:read' },
	// Mandanten (M35): only platform administrators (tenant:manage through a global binding).
	{
		label: m.ten_nav,
		href: '/tenants',
		icon: Building2,
		visible: () => isPlatformAdmin(),
		count: () => meTenant()?.tenants?.length
	},
	{
		label: m.nav_settings,
		href: '/settings',
		icon: Settings,
		visible: canOpenSettings,
		dot: () => updateHint.available,
		dotLabel: m.upd_available_label
	}
];

/** Personal pages: the user menu and the command palette (not in the sidebar). */
export const accountNav: NavItem[] = [
	{ label: m.settings_tab_account, href: '/account', icon: UserRound },
	{ label: m.user_menu_security, href: '/account/security', icon: ShieldCheck },
	{ label: m.user_menu_password, href: '/account#password', icon: KeyRound },
	{ label: m.user_menu_sessions, href: '/account#sessions', icon: MonitorSmartphone }
];

/** Navigation entries the user may see. */
export function visibleNav(items: NavItem[]): NavItem[] {
	return items.filter(
		(i) =>
			(!i.permission || session.can(i.permission)) &&
			(!i.anyPermission || session.canAny(i.anyPermission)) &&
			(!i.envPermission || canAnywhere(i.envPermission)) &&
			(!i.visible || i.visible())
	);
}
