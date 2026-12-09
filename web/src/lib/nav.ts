import {
	Archive,
	Bell,
	Bot,
	Boxes,
	CalendarClock,
	ClipboardCheck,
	Container,
	HardDrive,
	KeyRound,
	Layers,
	LayoutDashboard,
	ListChecks,
	Network,
	ScrollText,
	Server,
	Settings,
	ShieldAlert,
	ShieldCheck
} from '@lucide/svelte';
import type { Component } from 'svelte';
import { m } from '#lib/i18n.ts';
import { canAnywhere } from '#lib/git.ts';
import { session, type Permission } from '#lib/session.svelte.ts';

export interface NavItem {
	label: () => string;
	href: string;
	icon: Component;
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
}

export const primaryNav: NavItem[] = [
	{ label: m.nav_dashboard, href: '/', icon: LayoutDashboard },
	{ label: m.nav_containers, href: '/containers', icon: Container, permission: 'container:read' },
	{ label: m.nav_stacks, href: '/stacks', icon: Layers, permission: 'stack:read' },
	{ label: m.nav_hosts, href: '/hosts', icon: Server, permission: 'environment:read' },
	{ label: m.nav_images, href: '/images', icon: Boxes, permission: 'image:read' },
	{ label: m.nav_networks, href: '/networks', icon: Network, permission: 'network:read' },
	{ label: m.nav_volumes, href: '/volumes', icon: HardDrive, permission: 'volume:read' }
];

export const secondaryNav: NavItem[] = [
	{
		label: m.approval_nav,
		href: '/approvals',
		icon: ClipboardCheck,
		visible: () =>
			session.canAny(['assistant:use', 'assistant:manage']) || canAnywhere('approval:decide')
	},
	{ label: m.ai_nav, href: '/assistant', icon: Bot, permission: 'assistant:use' },
	{ label: m.nav_backups, href: '/backups', icon: Archive, permission: 'backup:read' },
	{ label: m.jobs_nav, href: '/jobs', icon: ListChecks, envPermission: 'job:read' },
	{ label: m.nav_schedules, href: '/schedules', icon: CalendarClock, envPermission: 'job:read' },
	{ label: m.scans_nav, href: '/scans', icon: ShieldAlert, envPermission: 'scan:read' },
	{ label: m.notify_nav, href: '/notifications', icon: Bell, permission: 'notification:read' },
	{ label: m.nav_audit, href: '/audit', icon: ScrollText, permission: 'audit:read' },
	{ label: m.git_nav, href: '/git-credentials', icon: KeyRound, permission: 'git:read' },
	{
		label: m.nav_access,
		href: '/access',
		icon: ShieldCheck,
		anyPermission: ['role:manage', 'user:manage', 'token:manage']
	},
	{ label: m.nav_settings, href: '/settings', icon: Settings }
];
