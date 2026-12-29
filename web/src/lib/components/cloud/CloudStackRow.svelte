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
	import { shortAppName } from '#lib/cloudapps.ts';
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

	/** CON10ER stopped it: the subscription ended or the workspace is locked. */
	const held = $derived(s.hold === 'cancelled' || s.hold === 'suspended');
	const upkeep = $derived(s.hold === 'maintenance');
	const busy = $derived(
		s.hold === 'resuming' || upkeep || (!held && s.lastOperation?.status === 'running')
	);
	const dot = $derived(
		busy
			? 'bg-brand-cyan'
			: s.status === 'running' && !held
				? 'bg-dot-ok'
				: s.status === 'partial' || held
					? 'bg-status-warning'
					: 'bg-dot-neutral'
	);
	const open = $derived(
		s.domain && s.status !== 'draft' && !s.hold ? `https://${s.domain}` : undefined
	);
</script>

<tr>
	<td class="max-w-72 max-sm:max-w-40">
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
				{app ? shortAppName({ name: app.appName }) : s.name}
				{#if app}<span class="block truncate text-xs font-normal text-ink-faint">
						{s.name}
					</span>{/if}
			</a>
		</span>
	</td>
	<td class="max-w-64 max-sm:hidden">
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
			{busy
				? upkeep
					? m.cloud_upkeep()
					: m.cloud_starting()
				: held
					? m.cloud_held()
					: s.status === 'running'
						? m.cloud_running()
						: stackStatusLabel(s.status)}
		</span>
		{#if s.setupApp && !held}
			<a
				href={s.id ? stackHref(s.id) : undefined}
				class="block text-xs font-semibold text-warning-ink hover:underline"
			>
				{m.appsetup_row()}
			</a>
		{/if}
	</td>
	<td class="tabular-nums max-sm:hidden">{s.services.total || '–'}</td>
	<td class="whitespace-nowrap text-ink-muted max-sm:hidden">
		{s.lastBackupAt ? backupWhen(s.lastBackupAt) : '–'}
	</td>
	<td>
		<span class="flex items-center justify-end gap-1.5">
			{#if open}
				<a href={open} target="_blank" rel="noopener" class="btn btn-secondary btn-sm text-ink">
					<ExternalLink class="size-3.5" aria-hidden="true" />
					<span class="max-sm:sr-only">{m.cloud_op_open()}</span>
					<span class="sr-only">: {s.name}</span>
				</a>
			{/if}
			<Menu
				label={m.cloud_op_more({ name: s.name })}
				{items}
				triggerClass="btn btn-secondary btn-sm grid w-9 place-items-center px-0 text-ink"
			>
				{#snippet trigger()}<Ellipsis class="size-4" aria-hidden="true" />{/snippet}
			</Menu>
		</span>
	</td>
</tr>
