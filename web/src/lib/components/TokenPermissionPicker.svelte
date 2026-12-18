<script lang="ts">
	import { ChevronRight, Search, X } from '@lucide/svelte';
	import type { PermissionInfo } from '#lib/api/client.ts';
	import { groupPermissions, permissionLabel, scopeLabel } from '#lib/access.ts';
	import { matchPermission, ownerHas } from '#lib/token-templates.ts';
	import { m } from '#lib/i18n.ts';

	// Detailed choice of a token's rights (0.6.0): searchable, groups collapsed with a
	// count, the chosen rights as removable chips that stay in view while scrolling.
	let {
		catalog,
		allowed,
		service = false,
		value = $bindable([])
	}: {
		catalog: PermissionInfo[];
		/** Rights of the token's owner; others are shown but cannot be chosen. */
		allowed?: string[];
		service?: boolean;
		value?: string[];
	} = $props();

	const id = $props.id();
	let query = $state('');
	let expanded = $state<string[]>([]);

	const selected = $derived(new Set(value));
	const label = (p: PermissionInfo) => permissionLabel(p.name, p.description);
	const groups = $derived(
		groupPermissions(catalog)
			.map((g) => ({
				...g,
				shown: g.items.filter((p) => matchPermission(p, label(p), query))
			}))
			.filter((g) => g.shown.length > 0)
	);
	const chosen = $derived(catalog.filter((p) => selected.has(p.name)));

	function set(names: string[], on: boolean) {
		const next = new Set(value);
		for (const n of names) {
			if (on && ownerHas(n, allowed)) next.add(n);
			else next.delete(n);
		}
		value = catalog.map((p) => p.name).filter((n) => next.has(n));
	}

	function toggleGroup(key: string) {
		expanded = expanded.includes(key) ? expanded.filter((k) => k !== key) : [...expanded, key];
	}

	const slug = (s: string) => s.replace(/[^a-z0-9]/gi, '-');
</script>

<div class="flex flex-col gap-3">
	<!-- Sticks to the top of the dialog body while the list scrolls (body padding 18 px). -->
	<div
		class="sticky -top-[18px] z-10 -mx-6 flex flex-col gap-2 border-b border-line bg-card px-6 py-2.5"
	>
		<div class="flex flex-wrap items-center gap-1.5" aria-live="polite">
			<span class="label-caps mr-1">{m.tok06_selected({ count: chosen.length })}</span>
			{#each chosen as p (p.name)}
				<span
					class="inline-flex items-center gap-1 rounded-full border border-select-line bg-select py-0.5 pr-1 pl-2.5 text-xs"
				>
					<code class="font-mono text-[11px]" title={label(p)}>{p.name}</code>
					<button
						type="button"
						class="grid size-4 place-items-center rounded-full text-ink-muted hover:bg-card hover:text-ink"
						aria-label={m.tok06_remove({ perm: label(p) })}
						onclick={() => set([p.name], false)}
					>
						<X class="size-3" aria-hidden="true" />
					</button>
				</span>
			{:else}
				<span class="text-xs text-ink-faint">{m.tok06_selected_none()}</span>
			{/each}
		</div>
		<label class="relative block">
			<span class="sr-only">{m.tok06_search()}</span>
			<Search
				class="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-ink-faint"
				aria-hidden="true"
			/>
			<input
				type="search"
				class="input w-full pl-9"
				placeholder={m.tok06_search_placeholder()}
				bind:value={query}
				autocomplete="off"
			/>
		</label>
	</div>

	{#if groups.length === 0}
		<p class="text-sm text-ink-muted">{m.tok06_no_match({ query: query.trim() })}</p>
	{/if}
	<ul class="flex flex-col gap-2">
		{#each groups as g (g.label)}
			{@const open = !!query.trim() || expanded.includes(g.label)}
			{@const own = g.items.filter((p) => ownerHas(p.name, allowed)).map((p) => p.name)}
			{@const count = g.items.filter((p) => selected.has(p.name)).length}
			{@const all = own.length > 0 && own.every((n) => selected.has(n))}
			<li class="rounded-lg border {count ? 'border-select-line' : 'border-line'}">
				<div class="flex items-center gap-2 px-3 py-2">
					<button
						type="button"
						class="flex min-w-0 flex-1 items-center gap-2 text-left"
						aria-expanded={open}
						aria-controls="{id}-{slug(g.label)}"
						onclick={() => toggleGroup(g.label)}
					>
						<ChevronRight
							class="size-4 shrink-0 text-ink-faint transition-transform {open ? 'rotate-90' : ''}"
							aria-hidden="true"
						/>
						<span class="text-sm font-semibold">{g.label}</span>
						<span class="text-xs {count ? 'font-medium text-brand-blue' : 'text-ink-faint'}">
							{m.tok06_group_count({ count, total: g.items.length })}
						</span>
					</button>
					{#if own.length}
						<button
							type="button"
							class="shrink-0 text-xs font-semibold text-brand-blue hover:underline"
							aria-label={all
								? m.perm_group_none_label({ group: g.label })
								: m.perm_group_all_label({ group: g.label })}
							onclick={() => set(own, !all)}
						>
							{all ? m.perm_group_none() : m.perm_group_all()}
						</button>
					{/if}
				</div>
				{#if open}
					<ul id="{id}-{slug(g.label)}" class="flex flex-col border-t border-line-soft px-3 py-1">
						{#each g.shown as p (p.name)}
							{@const has = ownerHas(p.name, allowed)}
							<li>
								<label
									class="flex items-start gap-2.5 py-1.5 text-sm {has
										? 'cursor-pointer'
										: 'cursor-not-allowed text-ink-faint'}"
								>
									<input
										type="checkbox"
										class="mt-0.5 size-4 shrink-0 accent-brand-blue"
										checked={selected.has(p.name)}
										disabled={!has}
										onchange={(e) => set([p.name], e.currentTarget.checked)}
										aria-describedby="{id}-{slug(p.name)}"
									/>
									<span class="min-w-0">
										<span class="block">{label(p)}</span>
										<span
											id="{id}-{slug(p.name)}"
											class="flex flex-wrap items-center gap-x-2 text-xs text-ink-faint"
										>
											<code class="font-mono text-[11px]">{p.name}</code>
											<span
												class={p.scope === 'environmentOnly'
													? 'font-semibold text-warning-ink'
													: ''}
											>
												{scopeLabel(p.scope)}
											</span>
											{#if !has}
												<span class="font-semibold text-warning-ink">
													{service ? m.tok06_not_owned_sa() : m.tok06_not_owned()}
												</span>
											{/if}
										</span>
									</span>
								</label>
							</li>
						{/each}
					</ul>
				{/if}
			</li>
		{/each}
	</ul>
</div>
