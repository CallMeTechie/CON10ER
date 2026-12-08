import {
	Archive,
	Boxes,
	CalendarClock,
	Container,
	HardDrive,
	Layers,
	LayoutDashboard,
	Network,
	ScrollText,
	Server,
	Settings
} from '@lucide/svelte';
import type { Component } from 'svelte';

export interface NavItem {
	label: string;
	href: string;
	icon: Component;
	/** Milestone that delivers the page; undefined means available now. */
	milestone?: string;
}

export const primaryNav: NavItem[] = [
	{ label: 'Dashboard', href: '/', icon: LayoutDashboard },
	{ label: 'Container', href: '/containers', icon: Container, milestone: 'M1' },
	{ label: 'Stacks', href: '/stacks', icon: Layers, milestone: 'M3' },
	{ label: 'Hosts', href: '/hosts', icon: Server, milestone: 'M2' },
	{ label: 'Images', href: '/images', icon: Boxes, milestone: 'M3' },
	{ label: 'Netzwerke', href: '/networks', icon: Network, milestone: 'M3' },
	{ label: 'Volumes', href: '/volumes', icon: HardDrive, milestone: 'M3' }
];

export const secondaryNav: NavItem[] = [
	{ label: 'Backups', href: '/backups', icon: Archive, milestone: 'M7' },
	{ label: 'Zeitpläne', href: '/schedules', icon: CalendarClock, milestone: 'M6' },
	{ label: 'Audit-Log', href: '/audit', icon: ScrollText, milestone: 'M1' },
	{ label: 'Einstellungen', href: '/settings', icon: Settings, milestone: 'M1' }
];
