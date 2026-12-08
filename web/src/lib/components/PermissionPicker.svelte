<script lang="ts">
	import type { PermissionInfo } from '#lib/api/client.ts';
	import { groupPermissions, permissionLabel, scopeLabel } from '#lib/access.ts';
	import { m } from '#lib/i18n.ts';

	let {
		catalog,
		value = $bindable([]),
		disabled = false,
		legend
	}: {
		catalog: PermissionInfo[];
		value?: string[];
		disabled?: boolean;
		legend: string;
	} = $props();

	const id = $props.id();
	const groups = $derived(groupPermissions(catalog));
	const selected = $derived(new Set(value));

	function toggle(name: string, on: boolean) {
		const next = new Set(value);
		if (on) next.add(name);
		else next.delete(name);
		value = catalog.map((p) => p.name).filter((n) => next.has(n));
	}

	function setGroup(items: PermissionInfo[], on: boolean) {
		const next = new Set(value);
		for (const p of items) {
			if (on) next.add(p.name);
			else next.delete(p.name);
		}
		value = catalog.map((p) => p.name).filter((n) => next.has(n));
	}
</script>

<fieldset class="flex flex-col gap-3" {disabled}>
	<legend class="mb-1 text-sm font-medium">
		{legend}
		<span class="ml-1 font-normal text-ink-faint">
			{m.perm_selected_count({ count: value.length, total: catalog.length })}
		</span>
	</legend>
	<div class="grid gap-3 md:grid-cols-2">
		{#each groups as g, gi (g.label)}
			{@const all = g.items.every((p) => selected.has(p.name))}
			<div class="rounded-lg border border-line p-3" role="group" aria-labelledby="{id}-g{gi}">
				<div class="mb-2 flex items-center justify-between gap-2">
					<h4 id="{id}-g{gi}" class="label-caps">{g.label}</h4>
					{#if !disabled}
						<button
							type="button"
							class="text-xs font-semibold text-brand-blue hover:underline"
							onclick={() => setGroup(g.items, !all)}
							aria-label={all
								? m.perm_group_none_label({ group: g.label })
								: m.perm_group_all_label({ group: g.label })}
						>
							{all ? m.perm_group_none() : m.perm_group_all()}
						</button>
					{/if}
				</div>
				<ul class="flex flex-col gap-2">
					{#each g.items as p (p.name)}
						<li>
							<label class="flex items-start gap-2.5 text-sm">
								<input
									type="checkbox"
									class="mt-0.5 size-4 shrink-0 accent-brand-blue"
									checked={selected.has(p.name)}
									onchange={(e) => toggle(p.name, e.currentTarget.checked)}
									aria-describedby="{id}-{p.name.replace(/[^a-z0-9]/g, '-')}"
								/>
								<span class="min-w-0">
									<span class="block">{permissionLabel(p.name, p.description)}</span>
									<span
										id="{id}-{p.name.replace(/[^a-z0-9]/g, '-')}"
										class="flex flex-wrap items-center gap-x-2 text-xs text-ink-faint"
									>
										<code class="font-mono">{p.name}</code>
										<span
											class={p.scope === 'environmentOnly' ? 'font-semibold text-warning-ink' : ''}
										>
											{scopeLabel(p.scope)}
										</span>
									</span>
								</span>
							</label>
						</li>
					{/each}
				</ul>
			</div>
		{/each}
	</div>
</fieldset>
