<script lang="ts">
	import { Server } from '@lucide/svelte';
	import AppIcon from '../apps/AppIcon.svelte';
	import type { AppSummary } from '#lib/apps.ts';
	import { ownHostsOnly, shortAppName, shortAppText } from '#lib/cloudapps.ts';
	import { m } from '#lib/i18n.ts';

	/** App with one button; `row` is the line of the list on small windows. */
	let {
		app,
		selected = false,
		row = false,
		primary = false,
		disabled = false,
		onstart
	}: {
		app: AppSummary;
		selected?: boolean;
		row?: boolean;
		primary?: boolean;
		disabled?: boolean;
		onstart: () => void;
	} = $props();
	const name = $derived(shortAppName(app));
</script>

{#if row}
	<div class="flex items-center gap-3 border-line-soft py-3 not-first:border-t">
		<AppIcon text={app.icon.text} color={app.icon.color} logo={app.icon.logoUrl} size="md" />
		<span class="flex min-w-0 flex-1 flex-col">
			<b class="truncate text-sm">{name}</b>
			<span class="truncate text-xs text-ink-muted">{shortAppText(app)}</span>
		</span>
		<button
			type="button"
			class="btn btn-sm shrink-0 {primary ? 'btn-primary' : 'btn-secondary text-ink'}"
			{disabled}
			onclick={onstart}
		>
			{m.cloud_start_btn()}<span class="sr-only">: {name}</span>
		</button>
	</div>
{:else}
	<div
		class="flex flex-col gap-3 rounded-xl bg-card {selected
			? 'border-2 border-brand-blue bg-[#F9FBFF] p-[15px]'
			: 'border border-line p-4'}"
	>
		<div class="flex items-start gap-3">
			<AppIcon text={app.icon.text} color={app.icon.color} logo={app.icon.logoUrl} size="md" />
			<span class="flex min-w-0 flex-1 flex-col gap-0.5">
				<b class="truncate text-[15px]" title={name}>{name}</b>
				<span class="line-clamp-2 min-h-8 text-xs leading-4 text-ink-muted">
					{shortAppText(app)}
				</span>
				{#if ownHostsOnly(app)}
					<span
						class="mt-1 inline-flex w-fit items-center gap-1 rounded-full bg-page px-2 py-0.5 text-[11px] font-semibold text-ink-muted"
					>
						<Server class="size-3" aria-hidden="true" />{m.cloud_app_own_only()}
					</span>
				{/if}
			</span>
		</div>
		<button
			type="button"
			class="btn btn-sm mt-auto justify-center {selected
				? 'btn-primary'
				: 'btn-secondary text-ink'}"
			aria-pressed={selected}
			{disabled}
			onclick={onstart}
		>
			{selected ? m.cloud_selected() : m.cloud_start_btn()}<span class="sr-only">: {name}</span>
		</button>
	</div>
{/if}
