import {
	Archive,
	Bell,
	BookText,
	Box,
	Clock,
	ClipboardCheck,
	Database,
	FileText,
	KeyRound,
	Layers,
	LayoutDashboard,
	ListChecks,
	Server,
	Settings,
	ShieldCheck,
	Users
} from '@lucide/svelte';
import ContainerIcon from '#lib/components/icons/ContainerIcon.svelte';
import NetworkIcon from '#lib/components/icons/NetworkIcon.svelte';
import type { Component } from 'svelte';
import { m } from '#lib/i18n.ts';
import { canAnywhere } from '#lib/git.ts';
import { kubernetesPrimaryNav } from '#lib/kubernetes-nav.svelte.ts';
import { session, type Permission } from '#lib/session.svelte.ts';
import { shellData } from '#lib/shell.svelte.ts';
import { updateHint } from '#lib/sysupdate.svelte.ts';

export interface NavItem {
	label: () => string;
	href: string;
	icon: Component<{ class?: string; strokeWidth?: number }>;
	/** Muted number after the label, e.g. how many containers there are. */
	count?: () => number | undefined;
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
	/** Only for Docker and Podman: dimmed with a note on other runtimes (e.g. Kubernetes). */
	dockerOnly?: boolean;
}

export const primaryNav: NavItem[] = [
	{ label: m.nav_dashboard, href: '/', icon: LayoutDashboard },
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
		count: () => shellData.counts.stacks
	},
	{
		label: m.nav_hosts,
		href: '/hosts',
		icon: Server,
		permission: 'environment:read',
		count: () => shellData.counts.hosts
	},
	{ label: m.nav_images, href: '/images', icon: Box, permission: 'image:read' },
	{ label: m.nav_networks, href: '/networks', icon: NetworkIcon, permission: 'network:read' },
	{ label: m.nav_volumes, href: '/volumes', icon: Database, permission: 'volume:read' }
];

// The AI assistant has its own status card at the bottom of the sidebar.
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
	{ label: m.nav_schedules, href: '/schedules', icon: Clock, envPermission: 'job:read' },
	{ label: m.jobs_nav, href: '/jobs', icon: ListChecks, envPermission: 'job:read' },
	{
		label: m.approval_nav,
		href: '/approvals',
		icon: ClipboardCheck,
		visible: () =>
			session.canAny(['assistant:use', 'assistant:manage']) || canAnywhere('approval:decide')
	},
	{ label: m.notify_nav, href: '/notifications', icon: Bell, permission: 'notification:read' },
	{ label: m.nav_audit, href: '/audit', icon: FileText, permission: 'audit:read' },
	{ label: m.git_nav, href: '/git-credentials', icon: KeyRound, permission: 'git:read' },
	{
		label: m.nav_access,
		href: '/access',
		icon: Users,
		anyPermission: ['role:manage', 'user:manage', 'token:manage']
	},
	{ label: m.hb_nav, href: '/handbook', icon: BookText, kbd: '?' },
	{
		label: m.nav_settings,
		href: '/settings',
		icon: Settings,
		dot: () => updateHint.available,
		dotLabel: m.upd_available_label
	}
];

/** Primary entries for the runtime of the host chosen in the sidebar. */
export function primaryNavFor(runtime: string | undefined): NavItem[] {
	if (runtime === 'kubernetes') return kubernetesPrimaryNav(primaryNav);
	return primaryNav;
}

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
