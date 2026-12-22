<script lang="ts" module>
	import type { StackApp } from '#lib/apps.ts';

	/** Apps of the stacks, asked once per stack: a stack keeps its app. */
	const known = new Map<string, StackApp | null>();
</script>

<script lang="ts">
	import { Ellipsis, ExternalLink, Layers } from '@lucide/svelte';
	import AppIcon from '../apps/AppIcon.svelte';
	import Menu, { type MenuEntry } from '../Menu.svelte';
	import { api, call, type StackSummary } from '#lib/api/client.ts';
	import { backupWhen } from '#lib/cloudbackup.ts';
	import { m } from '#lib/i18n.ts';
	import { stackHref, stackStatusLabel } from '#lib/stacks.ts';

	/** A stack in CON10ER Cloud: app, address, state, backup. */
	let { stack: s, items }: { stack: StackSummary; items: MenuEntry[] } = $props();

	let app = $state<StackApp | null>(null);
	$effect(() => {
		const id = s.id;
		if (!id) return;
		const cached = known.get(id);
		if (cached !== undefined) {
			app = cached;
			return;
		}
		call(api.GET('/stacks/{stackId}/app', { params: { path: { stackId: id } } }))
			.catch(() => null)
			.then((a) => {
				known.set(id, a ?? null);
				if (s.id === id) app = a ?? null;
			});
	});

	const busy = $derived(s.lastOperation?.status === 'running');
	const dot = $derived(
		busy
			? 'bg-brand-cyan'
			: s.status === 'running'
				? 'bg-dot-ok'
				: s.status === 'partial'
					? 'bg-status-warning'
					: 'bg-dot-neutral'
	);
	const open = $derived(s.domain && s.status !== 'draft' ? `https://${s.domain}` : undefined);
</script>

<tr>
	<td class="max-w-72">
		<span class="flex items-center gap-3">
			{#if app}
				<AppIcon text={app.icon.text} color={app.icon.color} logo={app.icon.logoUrl} size="sm" />
			{:else}
				<span
					class="grid size-8 shrink-0 place-items-center rounded-lg border border-line bg-page text-ink-muted"
					aria-hidden="true"
				>
					<Layers class="size-4" />
				</span>
			{/if}
			<a
				href={s.id ? stackHref(s.id) : undefined}
				class="truncate font-semibold text-ink hover:text-brand-blue hover:underline"
			>
				{s.name}
			</a>
		</span>
	</td>
	<td class="max-w-64">
		{#if open}
			<a
				href={open}
				target="_blank"
				rel="noopener"
				class="block truncate text-brand-blue hover:underline"
				title={s.domain}
			>
				{s.domain}
			</a>
		{:else}
			<span class="block truncate text-ink-faint">{s.domain ?? '–'}</span>
		{/if}
	</td>
	<td class="whitespace-nowrap">
		<span class="inline-flex items-center gap-2">
			<span class="size-2 shrink-0 rounded-full {dot}" aria-hidden="true"></span>
			{busy ? m.cloud_starting() : stackStatusLabel(s.status)}
		</span>
	</td>
	<td class="tabular-nums">{s.services.total || '–'}</td>
	<td class="whitespace-nowrap text-ink-muted">
		{s.lastBackupAt ? backupWhen(s.lastBackupAt) : '–'}
	</td>
	<td>
		<span class="flex items-center justify-end gap-1.5">
			{#if open}
				<a href={open} target="_blank" rel="noopener" class="btn btn-secondary btn-sm text-ink">
					{m.cloud_op_open()}<ExternalLink class="size-3.5" aria-hidden="true" />
					<span class="sr-only">: {s.name}</span>
				</a>
			{/if}
			<Menu label={m.cloud_op_more({ name: s.name })} {items}>
				{#snippet trigger()}<Ellipsis class="size-4" aria-hidden="true" />{/snippet}
			</Menu>
		</span>
	</td>
</tr>
