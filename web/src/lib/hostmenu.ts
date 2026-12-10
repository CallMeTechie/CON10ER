/** Action menu of a host, shared by the card and the list view of the hosts page. */
import {
	KeyRound,
	Pencil,
	ShieldCheck,
	SquareTerminal,
	ToggleLeft,
	ToggleRight,
	Trash2
} from '@lucide/svelte';
import type { MenuEntry } from '#lib/components/Menu.svelte';
import type { Environment } from '#lib/api/client.ts';
import { session } from '#lib/session.svelte.ts';
import { m } from '#lib/i18n.ts';

export interface HostMenuActions {
	canManage: boolean;
	onenroll: () => void;
	/** Opens the edit panel (name, location, labels). */
	onrename: () => void;
	/** Opens the scanner settings of the host. */
	onscansettings?: () => void;
	ondelete: () => void;
	/** Switch the host terminal on or off (needs settings:manage). */
	onhostshell?: (on: boolean) => void;
}

export function hostMenuEntries(env: Environment, a: HostMenuActions): MenuEntry[] {
	const isAgent = env.kind === 'agent';
	const isPrimary = env.primary ?? env.kind === 'local';
	const canSwitchShell = session.can('settings:manage');
	const canOpenShell = session.canEnv('host:shell', env.id);
	const onhostshell = a.onhostshell;
	return [
		...(isAgent && env.status === 'pending' && a.canManage
			? [{ label: m.hosts_enroll_action(), icon: KeyRound, onselect: a.onenroll }]
			: []),
		...(a.canManage ? [{ label: m.scans_host_edit(), icon: Pencil, onselect: a.onrename }] : []),
		...(a.canManage && a.onscansettings
			? [{ label: m.host2_menu_scan_settings(), icon: ShieldCheck, onselect: a.onscansettings }]
			: []),
		...(env.hostShellEnabled && canOpenShell
			? [
					{
						label: m.host_shell_open(),
						icon: SquareTerminal,
						href: `/hosts/${encodeURIComponent(env.id)}/terminal`
					}
				]
			: []),
		...(isAgent && canSwitchShell && onhostshell
			? [
					{
						label: env.hostShellEnabled
							? m.host_card_shell_turn_off()
							: m.host_card_shell_turn_on(),
						icon: env.hostShellEnabled ? ToggleRight : ToggleLeft,
						onselect: () => onhostshell(!env.hostShellEnabled)
					}
				]
			: []),
		...(a.canManage
			? [
					'separator' as const,
					{
						label: m.hosts_delete(),
						icon: Trash2,
						danger: true,
						disabled: isPrimary,
						hint: isPrimary ? m.hosts_delete_local_hint_short() : undefined,
						onselect: a.ondelete
					}
				]
			: [])
	];
}
