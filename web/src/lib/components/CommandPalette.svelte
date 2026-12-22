<script lang="ts">
	import { goto } from '$app/navigation';
	import { BookText, Languages, Layers, LogOut, Search, Server, Settings } from '@lucide/svelte';
	import type { Component } from 'svelte';
	import AssistantIcon from './icons/AssistantIcon.svelte';
	import ContainerIcon from './icons/ContainerIcon.svelte';
	import Spinner from './Spinner.svelte';
	import { api, call, type ContainerSummary, type StackSummary } from '#lib/api/client.ts';
	import {
		accountNav,
		bottomNav,
		currentNavRuntime,
		navForRuntime,
		secondaryNav,
		visibleNav
	} from '#lib/nav.ts';
	import { session } from '#lib/session.svelte.ts';
	import { visibleSettings } from '#lib/settings-nav.ts';
	import { shellData } from '#lib/shell.svelte.ts';
	import { stackHref } from '#lib/stacks.ts';
	import { handbookHref, loadHandbookIndex, type HandbookIndex } from '#lib/handbook.ts';
	import { getLocale, m, setLocale } from '#lib/i18n.ts';

	let { open = $bindable(false) }: { open?: boolean } = $props();

	type Group = 'pages' | 'commands' | 'hosts' | 'containers' | 'stacks' | 'handbook';
	interface Entry {
		key: string;
		group: Group;
		label: string;
		hint?: string;
		/** Further text the search looks at (not shown). */
		extra?: string;
		icon: Component<{ class?: string; strokeWidth?: number }>;
		href?: string;
		run?: () => void;
	}

	const id = $props.id();
	let dialog: HTMLDialogElement | undefined = $state();
	let input: HTMLInputElement | undefined = $state();
	let query = $state('');
	let active = $state(0);
	let loading = $state(false);
	let containers = $state<{ envId: string; host: string; c: ContainerSummary }[]>([]);
	let stacks = $state<{ envId: string; host: string; s: StackSummary }[]>([]);
	let handbook = $state<HandbookIndex | undefined>();

	const groupLabel: Record<Group, () => string> = {
		pages: m.shell_palette_group_pages,
		commands: m.shell_palette_group_commands,
		hosts: m.shell_palette_group_hosts,
		containers: m.shell_palette_group_containers,
		stacks: m.shell_palette_group_stacks,
		handbook: m.hb_palette_group
	};

	$effect(() => {
		if (!dialog) return;
		if (open && !dialog.open) {
			query = '';
			active = 0;
			dialog.showModal();
			input?.focus();
			void load();
		}
		if (!open && dialog.open) dialog.close();
	});

	/** Loads hosts, containers and stacks for the search; a failing host is left out. */
	async function load() {
		loading = true;
		loadHandbookIndex().then(
			(i) => (handbook = i),
			() => undefined
		);
		if (!shellData.environments) await shellData.refresh();
		const online = (shellData.environments ?? []).filter((e) => e.status === 'online');
		const cs: typeof containers = [];
		const ss: typeof stacks = [];
		await Promise.all(
			online.flatMap((e) => [
				session.canEnv('container:read', e.id)
					? call(
							api.GET('/environments/{envId}/containers', {
								params: { path: { envId: e.id }, query: { all: true } }
							})
						)
							.then((list) => list.forEach((c) => cs.push({ envId: e.id, host: e.name, c })))
							.catch(() => undefined)
					: Promise.resolve(),
				session.canEnv('stack:read', e.id)
					? call(api.GET('/environments/{envId}/stacks', { params: { path: { envId: e.id } } }))
							.then((list) => list.forEach((s) => ss.push({ envId: e.id, host: e.name, s })))
							.catch(() => undefined)
					: Promise.resolve()
			])
		);
		containers = cs.sort((a, b) => a.c.name.localeCompare(b.c.name));
		stacks = ss.sort((a, b) => a.s.name.localeCompare(b.s.name));
		loading = false;
	}

	const other = getLocale() === 'de' ? 'en' : 'de';

	const entries = $derived.by((): Entry[] => {
		const pages: Entry[] = [
			...visibleNav(navForRuntime(currentNavRuntime())),
			...visibleNav(secondaryNav),
			...visibleNav(bottomNav),
			...accountNav
		].map((n) => ({
			key: `page:${n.href}`,
			group: 'pages',
			label: n.label(),
			icon: n.icon,
			href: n.href
		}));
		// Every settings page the user may open, named with its level (0.6.0).
		for (const g of visibleSettings()) {
			for (const i of g.items) {
				if (pages.some((p) => p.href === i.href)) continue;
				pages.push({
					key: `page:${i.href}`,
					group: 'pages',
					label: `${i.label()} · ${g.title()}`,
					icon: Settings,
					href: i.href
				});
			}
		}
		if (session.can('assistant:use')) {
			pages.push({
				key: 'page:/assistant',
				group: 'pages',
				label: m.shell_ai_title(),
				icon: AssistantIcon,
				href: '/assistant'
			});
		}
		const commands: Entry[] = [
			{
				key: 'cmd:language',
				group: 'commands',
				label: m.shell_palette_language({
					language: other === 'en' ? m.shell_language_en() : m.shell_language_de()
				}),
				icon: Languages,
				run: () => setLocale(other)
			},
			{
				key: 'cmd:logout',
				group: 'commands',
				label: m.user_menu_logout(),
				icon: LogOut,
				run: () => void session.logout()
			}
		];
		const hosts: Entry[] = session.can('environment:read')
			? (shellData.cloudOnly ? [] : shellData.shown).map((e) => ({
					key: `host:${e.id}`,
					group: 'hosts',
					label: e.name,
					hint: e.hostname,
					icon: Server,
					href: `/containers?env=${encodeURIComponent(e.id)}`
				}))
			: [];
		const cs: Entry[] = containers.map(({ envId, host, c }) => ({
			key: `container:${envId}:${c.id}`,
			group: 'containers',
			label: c.name,
			hint: m.shell_palette_on_host({ host }),
			icon: ContainerIcon,
			href: `/containers/${encodeURIComponent(envId)}/${encodeURIComponent(c.id)}`
		}));
		const ss: Entry[] = stacks.map(({ envId, host, s }) => ({
			key: `stack:${envId}:${s.id ?? s.name}`,
			group: 'stacks',
			label: s.name,
			hint: m.shell_palette_on_host({ host }),
			icon: Layers,
			href: s.id ? stackHref(s.id) : `/stacks?env=${encodeURIComponent(envId)}`
		}));
		const hb: Entry[] = (handbook?.chapters ?? []).flatMap((c) =>
			c.articles.map((a) => ({
				key: `handbook:${a.slug}`,
				group: 'handbook' as const,
				label: a.title,
				hint: c.title,
				extra: a.summary,
				icon: BookText,
				href: handbookHref(a.slug)
			}))
		);
		return [...pages, ...commands, ...hosts, ...cs, ...ss, ...hb];
	});

	const results = $derived.by(() => {
		const q = query.trim().toLowerCase();
		if (!q) return entries.filter((e) => e.group === 'pages' || e.group === 'commands');
		const scored = entries
			.map((e) => {
				const l = e.label.toLowerCase();
				const score = l.startsWith(q)
					? 0
					: l.includes(q)
						? 1
						: (e.hint ?? '').toLowerCase().includes(q)
							? 2
							: (e.extra ?? '').toLowerCase().includes(q)
								? 3
								: -1;
				return { e, score };
			})
			.filter((x) => x.score >= 0);
		const order: Group[] = ['pages', 'hosts', 'containers', 'stacks', 'handbook', 'commands'];
		const out: Entry[] = [];
		for (const g of order) {
			out.push(
				...scored
					.filter((x) => x.e.group === g)
					.sort((a, b) => a.score - b.score)
					.slice(0, g === 'pages' || g === 'commands' ? 20 : g === 'handbook' ? 5 : 8)
					.map((x) => x.e)
			);
			if (g === 'handbook') {
				out.push({
					key: 'handbook:search',
					group: 'handbook',
					label: m.hb_palette_search({ query: query.trim() }),
					icon: Search,
					href: `/handbook/search?q=${encodeURIComponent(query.trim())}`
				});
			}
		}
		return out;
	});

	$effect(() => {
		void query;
		active = 0;
	});

	function choose(e: Entry | undefined) {
		if (!e) return;
		open = false;
		if (e.run) e.run();
		else if (e.href) void goto(e.href);
	}

	function scrollActive() {
		requestAnimationFrame(() =>
			document.getElementById(`${id}-opt-${active}`)?.scrollIntoView({ block: 'nearest' })
		);
	}

	function onKeydown(e: KeyboardEvent) {
		const n = results.length;
		if (e.key === 'ArrowDown' && n) {
			active = (active + 1) % n;
			scrollActive();
		} else if (e.key === 'ArrowUp' && n) {
			active = (active - 1 + n) % n;
			scrollActive();
		} else if (e.key === 'Home' && e.ctrlKey) {
			active = 0;
			scrollActive();
		} else if (e.key === 'End' && e.ctrlKey) {
			active = Math.max(0, n - 1);
			scrollActive();
		} else if (e.key === 'Enter') {
			choose(results[active]);
		} else {
			return;
		}
		e.preventDefault();
	}

	function onBackdrop(e: MouseEvent) {
		if (e.target === dialog) open = false;
	}
</script>

<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_noninteractive_element_interactions -->
<dialog
	bind:this={dialog}
	class="mx-auto mt-[12vh] w-[calc(100vw-2rem)] max-w-xl rounded-(--radius-card) border border-line bg-card p-0 text-ink shadow-xl"
	aria-label={m.shell_palette_title()}
	onclose={() => (open = false)}
	onclick={onBackdrop}
>
	<div class="flex items-center gap-3 border-b border-line px-4">
		<Search class="size-4 shrink-0 text-ink-faint" />
		<input
			bind:this={input}
			bind:value={query}
			type="text"
			role="combobox"
			aria-expanded="true"
			aria-controls="{id}-list"
			aria-activedescendant={results.length ? `${id}-opt-${active}` : undefined}
			aria-autocomplete="list"
			aria-label={m.shell_palette_placeholder()}
			placeholder={m.shell_palette_placeholder()}
			autocomplete="off"
			spellcheck="false"
			class="h-12 min-w-0 flex-1 bg-transparent text-[15px] outline-none placeholder:text-ink-faint"
			onkeydown={onKeydown}
		/>
		{#if loading}<Spinner />{/if}
	</div>
	<div
		id="{id}-list"
		role="listbox"
		aria-label={m.shell_palette_title()}
		class="max-h-[50vh] overflow-y-auto p-1.5"
	>
		{#each results as e, i (e.key)}
			{#if i === 0 || results[i - 1]?.group !== e.group}
				<div
					class="px-3 pt-2.5 pb-1 text-[11px] font-semibold tracking-[0.08em] text-ink-faint uppercase"
					role="presentation"
				>
					{groupLabel[e.group]()}
				</div>
			{/if}
			<div
				id="{id}-opt-{i}"
				role="option"
				tabindex="-1"
				aria-selected={i === active}
				class="flex cursor-pointer items-center gap-3 rounded-lg px-3 py-2 text-sm
					{i === active ? 'bg-select text-ink' : 'text-ink-muted'}"
				onclick={() => choose(e)}
				onmousemove={() => (active = i)}
			>
				<e.icon class="size-4 shrink-0" strokeWidth={1.8} />
				<span class="min-w-0 flex-1 truncate font-medium text-ink">{e.label}</span>
				{#if e.hint}<span class="shrink-0 truncate text-xs text-ink-faint">{e.hint}</span>{/if}
			</div>
		{:else}
			<p class="px-3 py-6 text-center text-sm text-ink-muted">
				{loading ? m.shell_palette_loading() : m.shell_palette_empty()}
			</p>
		{/each}
	</div>
	<div
		class="flex items-center justify-between border-t border-line px-4 py-2 text-xs text-ink-faint"
	>
		<span>{m.shell_palette_hint()}</span>
		<span class="sr-only" role="status">{m.shell_palette_results({ count: results.length })}</span>
	</div>
</dialog>
