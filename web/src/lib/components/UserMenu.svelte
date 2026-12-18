<script lang="ts">
	import UserAvatar from './UserAvatar.svelte';
	import { ChevronDown, Languages, LogOut } from '@lucide/svelte';
	import Menu, { type MenuEntry } from './Menu.svelte';
	import { accountNav } from '#lib/nav.ts';
	import { session } from '#lib/session.svelte.ts';
	import { getLocale, m, roleLabel, setLocale } from '#lib/i18n.ts';

	let {
		sidebar = false,
		onnavigate
	}: {
		/** The user block at the bottom of the sidebar (dark menu). */
		sidebar?: boolean;
		onnavigate?: () => void;
	} = $props();

	const user = $derived(session.user);
	const name = $derived(user?.displayName || user?.username || '?');

	// Personal things only (0.4.3): tenant and server pages are in the sidebar.
	const items: MenuEntry[] = $derived([
		...accountNav.map((n): MenuEntry => ({
			label: n.label(),
			icon: n.icon,
			href: n.href,
			onselect: () => onnavigate?.()
		})),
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
				<UserAvatar {user} size="sm" />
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
				<UserAvatar {user} size="sm" />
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
