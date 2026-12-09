<script lang="ts">
	import { CircleAlert } from '@lucide/svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { CRON_PRESETS, formatInZone, type CronPreview } from '#lib/jobs.ts';
	import { getLocale, m } from '#lib/i18n.ts';

	let {
		value = $bindable(''),
		timezone,
		valid = $bindable(false),
		disabled = false
	}: {
		value?: string;
		timezone: string;
		/** Set from the server's preview: the expression parses. */
		valid?: boolean;
		disabled?: boolean;
	} = $props();

	const id = $props.id();
	let preview = $state<CronPreview | undefined>();
	let loading = $state(false);
	let failure = $state('');

	// Ask the server (debounced) for the description and the next runs.
	$effect(() => {
		const cron = value.trim();
		const tz = timezone;
		failure = '';
		if (!cron) {
			preview = undefined;
			valid = false;
			return;
		}
		loading = true;
		let stale = false;
		const timer = setTimeout(async () => {
			try {
				const p = await call(
					api.GET('/cron-preview', {
						params: {
							query: {
								cron,
								timezone: tz || undefined,
								count: 5,
								lang: getLocale() === 'en' ? 'en' : 'de'
							}
						}
					})
				);
				if (stale) return;
				preview = p;
				valid = p.valid;
			} catch (err) {
				if (stale) return;
				failure = errorMessage(err);
				valid = false;
			} finally {
				if (!stale) loading = false;
			}
		}, 300);
		return () => {
			stale = true;
			clearTimeout(timer);
		};
	});

	const invalid = $derived(!!preview && !preview.valid && !loading);
</script>

<div class="flex flex-col gap-2">
	<label for="{id}-cron" class="text-sm font-medium">{m.schedules_field_cron()}</label>
	<div class="flex flex-wrap gap-1.5" role="group" aria-label={m.schedules_presets()}>
		{#each CRON_PRESETS as p (p.cron)}
			<button
				type="button"
				class="btn btn-sm {value.trim() === p.cron ? 'btn-primary' : 'btn-secondary'}"
				aria-pressed={value.trim() === p.cron}
				{disabled}
				onclick={() => (value = p.cron)}
			>
				{p.label()}
			</button>
		{/each}
	</div>
	<input
		id="{id}-cron"
		class="input font-mono"
		bind:value
		placeholder="30 3 * * *"
		autocomplete="off"
		spellcheck="false"
		required
		{disabled}
		aria-invalid={invalid ? 'true' : undefined}
		aria-describedby="{id}-hint {id}-preview"
	/>
	<p id="{id}-hint" class="text-xs text-ink-faint">{m.schedules_cron_hint()}</p>
	<div
		id="{id}-preview"
		class="rounded-lg border border-line bg-line-soft px-3 py-2.5 text-sm"
		aria-live="polite"
	>
		{#if failure}
			<p class="text-danger-ink">{failure}</p>
		{:else if !value.trim()}
			<p class="text-ink-muted">{m.schedules_cron_empty()}</p>
		{:else if !preview}
			<p class="text-ink-muted">{m.common_loading()}</p>
		{:else if !preview.valid}
			<p class="flex items-start gap-2 font-medium text-danger-ink">
				<CircleAlert class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
				{m.schedules_cron_invalid({ error: preview.error ?? '' })}
			</p>
		{:else}
			<p class="font-medium">{preview.description}</p>
			<p class="mt-1.5 text-xs font-semibold tracking-wide text-ink-muted uppercase">
				{m.schedules_next_runs()}
			</p>
			<ol class="mt-1 flex flex-col gap-0.5 font-mono text-[12.5px] text-ink-muted">
				{#each preview.next as t (t)}
					<li><time datetime={t}>{formatInZone(t, timezone || 'UTC')}</time></li>
				{/each}
			</ol>
		{/if}
	</div>
</div>
