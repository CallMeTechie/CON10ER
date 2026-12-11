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
	import { menuNav, visibleNav } from '#lib/nav.ts';
	import { session } from '#lib/session.svelte.ts';
	import { getLocale, m, roleLabel, setLocale } from '#lib/i18n.ts';

	let {
		sidebar = false,
		onnavigate
	}: {
		/** The user block at the bottom of the sidebar; it also lists the pages of `menuNav`. */
		sidebar?: boolean;
		onnavigate?: () => void;
	} = $props();

	const user = $derived(session.user);
	const name = $derived(user?.displayName || user?.username || '?');
	// "Admin" → "AD", "Anna Berg" → "AB".
	const initials = $derived.by(() => {
		const words = name.split(/\s+/).filter(Boolean);
		const raw = words.length > 1 ? words.map((p) => p[0]).join('') : (words[0] ?? '?');
		return raw.slice(0, 2).toUpperCase();
	});

	const pages: MenuEntry[] = $derived(
		sidebar
			? visibleNav(menuNav).map((n) => ({
					label: n.label(),
					icon: n.icon,
					href: n.href,
					onselect: () => onnavigate?.()
				}))
			: []
	);

	const items: MenuEntry[] = $derived([
		...pages,
		...(pages.length ? (['separator'] as MenuEntry[]) : []),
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
	{#if sidebar}
		<Menu
			label={m.user_menu_label({ name })}
			{items}
			align="start"
			dark
			triggerClass="flex w-full items-center gap-2.5 rounded-lg px-1.5 py-2 text-left hover:bg-nav-raised"
		>
			{#snippet trigger()}
				<span
					class="grid size-8 shrink-0 place-items-center rounded-full bg-brand-blue text-xs font-semibold text-white"
					aria-hidden="true"
				>
					{initials}
				</span>
				<span class="flex min-w-0 flex-col text-[13px]">
					<span class="truncate font-medium text-brand-light">{name}</span>
					<span class="truncate text-xs text-nav-muted">{roleLabel(user.role)}</span>
				</span>
			{/snippet}
		</Menu>
	{:else}
		<Menu
			label={m.user_menu_label({ name })}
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
					<span class="text-[13px] font-medium">{name}</span>
					<span class="text-xs text-ink-faint">{roleLabel(user.role)}</span>
				</span>
				<ChevronDown class="size-4 text-ink-faint" aria-hidden="true" />
			{/snippet}
			{#snippet header()}
				<div class="border-b border-line px-3 pt-2 pb-2.5 sm:hidden">
					<p class="text-sm font-semibold">{name}</p>
					<p class="text-xs text-ink-faint">{roleLabel(user.role)}</p>
				</div>
			{/snippet}
		</Menu>
	{/if}
{/if}
