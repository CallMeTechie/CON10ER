<script lang="ts">
	import {
		ChevronDown,
		KeyRound,
		Languages,
		LogOut,
		MonitorSmartphone,
		ShieldCheck
	} from '@lucide/svelte';
	import Menu, { type MenuEntry } from './Menu.svelte';
	import { session } from '#lib/session.svelte.ts';
	import { getLocale, m, roleLabel, setLocale } from '#lib/i18n.ts';

	const user = $derived(session.user);
	const initials = $derived(
		(user?.displayName || user?.username || '?')
			.split(/\s+/)
			.map((p) => p[0])
			.join('')
			.slice(0, 2)
			.toUpperCase()
	);

	const items: MenuEntry[] = $derived([
		{ label: m.user_menu_security(), icon: ShieldCheck, href: '/account/security' },
		{ label: m.user_menu_password(), icon: KeyRound, href: '/settings?tab=account#password' },
		{
			label: m.user_menu_sessions(),
			icon: MonitorSmartphone,
			href: '/settings?tab=account#sessions'
		},
		{
			label: m.shell_palette_language({
				language: getLocale() === 'de' ? m.shell_language_en() : m.shell_language_de()
			}),
			icon: Languages,
			onselect: () => setLocale(getLocale() === 'de' ? 'en' : 'de')
		},
		'separator',
		{ label: m.user_menu_logout(), icon: LogOut, onselect: () => session.logout() }
	]);
</script>

{#if user}
	<Menu
		label={m.user_menu_label({ name: user.displayName || user.username })}
		{items}
		triggerClass="flex items-center gap-2.5 rounded-lg py-1 pr-2 pl-1 hover:bg-line-soft"
	>
		{#snippet trigger()}
			<span
				class="grid size-8 place-items-center rounded-full bg-brand-blue text-xs font-semibold text-white"
				aria-hidden="true"
			>
				{initials}
			</span>
			<span class="hidden flex-col text-left leading-tight sm:flex">
				<span class="text-[13px] font-medium">{user.displayName || user.username}</span>
				<span class="text-xs text-ink-faint">{roleLabel(user.role)}</span>
			</span>
			<ChevronDown class="size-4 text-ink-faint" aria-hidden="true" />
		{/snippet}
		{#snippet header()}
			<div class="border-b border-line px-3 pt-2 pb-2.5 sm:hidden">
				<p class="text-sm font-semibold">{user.displayName || user.username}</p>
				<p class="text-xs text-ink-faint">{roleLabel(user.role)}</p>
			</div>
		{/snippet}
	</Menu>
{/if}
