<script lang="ts">
	import Modal from '#lib/components/Modal.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import Toggle from '#lib/components/Toggle.svelte';
	import { api, call, errorMessage, type Environment } from '#lib/api/client.ts';
	import { m } from '#lib/i18n.ts';
	import type { UptimeCheck, UptimeCheckInput, UptimeSuggestion } from '#lib/monitoring.ts';
	import { isPlatformAdmin } from '#lib/tenants.ts';
	import { onOpen } from '#lib/dialog-open.svelte.ts';

	/** Create or edit an uptime check; route domains are offered as suggestions. */
	let {
		open = $bindable(false),
		check,
		onsaved
	}: { open?: boolean; check?: UptimeCheck; onsaved: () => void } = $props();

	const defaults: UptimeCheckInput = {
		name: '',
		kind: 'http',
		target: '',
		intervalSeconds: 60,
		timeoutSeconds: 10,
		slowMs: 1000,
		tlsWarnDays: 14,
		secondEnvironmentId: '',
		enabled: true
	};
	let form = $state<UptimeCheckInput>({ ...defaults });
	let suggestions = $state<UptimeSuggestion[]>([]);
	let agents = $state<Environment[]>([]);
	let failure = $state('');
	let busy = $state(false);

	onOpen(
		() => open,
		() => {
			failure = '';
			form = check
				? {
						name: check.name,
						kind: check.kind,
						target: check.target,
						expectStatus: check.expectStatus,
						expectBody: check.expectBody,
						intervalSeconds: check.intervalSeconds,
						timeoutSeconds: check.timeoutSeconds,
						slowMs: check.slowMs,
						tlsWarnDays: check.tlsWarnDays,
						secondEnvironmentId: check.secondEnvironmentId,
						allowInternal: check.allowInternal,
						enabled: check.enabled
					}
				: { ...defaults };
			if (!check) {
				call(api.GET('/monitoring/uptime-suggestions'))
					.then((s) => (suggestions = s))
					.catch(() => (suggestions = []));
			}
			call(api.GET('/environments'))
				.then((list) => (agents = list.filter((e) => e.kind === 'agent')))
				.catch(() => (agents = []));
		}
	);

	function suggest(s: UptimeSuggestion) {
		form = { ...form, name: s.name, kind: s.kind, target: s.target };
	}

	async function save() {
		busy = true;
		try {
			const body = { ...form, secondEnvironmentId: form.secondEnvironmentId ?? '' };
			if (form.kind !== 'http') {
				body.expectStatus = '';
				body.expectBody = '';
			}
			if (check) {
				await call(
					api.PATCH('/monitoring/uptime-checks/{checkId}', {
						params: { path: { checkId: check.id } },
						body
					})
				);
			} else {
				await call(api.POST('/monitoring/uptime-checks', { body }));
			}
			open = false;
			onsaved();
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}

	const placeholder = $derived(
		form.kind === 'http'
			? 'https://akten.example.de/health'
			: form.kind === 'tls'
				? 'akten.example.de:443'
				: 'mail.example.de:993'
	);
</script>

<Modal
	bind:open
	title={check ? m.mon_up_edit_title({ name: check.name }) : m.mon_up_add_title()}
	description={m.mon_up_dialog_desc()}
	size="lg"
>
	<form
		id="uptime-form"
		class="flex flex-col gap-4"
		onsubmit={(e) => {
			e.preventDefault();
			void save();
		}}
	>
		{#if failure}<Notice kind="error" title={m.mon_save_failed()}>{failure}</Notice>{/if}
		{#if !check && suggestions.length}
			<div class="flex flex-col gap-1.5">
				<span class="text-sm font-medium">{m.mon_up_suggestions()}</span>
				<div class="flex flex-wrap gap-1.5">
					{#each suggestions.slice(0, 8) as s (s.kind + s.target)}
						<button
							type="button"
							class="rounded-full border border-line px-2.5 py-1 text-xs hover:bg-select"
							onclick={() => suggest(s)}
						>
							<span class="font-semibold uppercase">{s.kind}</span>
							{s.hostname}
						</button>
					{/each}
				</div>
			</div>
		{/if}
		<div class="grid gap-4 sm:grid-cols-[1fr_140px]">
			<label class="flex flex-col gap-1.5">
				<span class="text-sm font-medium">{m.mon_up_name()}</span>
				<input class="input" bind:value={form.name} required maxlength="100" />
			</label>
			<label class="flex flex-col gap-1.5">
				<span class="text-sm font-medium">{m.mon_up_kind()}</span>
				<select class="input" bind:value={form.kind}>
					<option value="http">HTTP</option>
					<option value="tcp">TCP</option>
					<option value="tls">{m.mon_up_kind_tls()}</option>
				</select>
			</label>
		</div>
		<label class="flex flex-col gap-1.5">
			<span class="text-sm font-medium">{m.mon_up_target()}</span>
			<input class="input font-mono" bind:value={form.target} required {placeholder} />
			<span class="text-xs text-ink-faint">{m.mon_up_target_hint()}</span>
		</label>
		{#if form.kind === 'http'}
			<div class="grid gap-4 sm:grid-cols-2">
				<label class="flex flex-col gap-1.5">
					<span class="text-sm font-medium">{m.mon_up_status()}</span>
					<input class="input" bind:value={form.expectStatus} placeholder="200-399" />
				</label>
				<label class="flex flex-col gap-1.5">
					<span class="text-sm font-medium">{m.mon_up_body()}</span>
					<input class="input" bind:value={form.expectBody} placeholder={m.mon_optional()} />
				</label>
			</div>
		{/if}
		<div class="grid gap-4 sm:grid-cols-3">
			<label class="flex flex-col gap-1.5">
				<span class="text-sm font-medium">{m.mon_up_interval()}</span>
				<input class="input" type="number" min="30" max="3600" bind:value={form.intervalSeconds} />
			</label>
			{#if form.kind === 'tls'}
				<label class="flex flex-col gap-1.5">
					<span class="text-sm font-medium">{m.mon_up_warn_days()}</span>
					<input class="input" type="number" min="1" max="90" bind:value={form.tlsWarnDays} />
				</label>
			{:else}
				<label class="flex flex-col gap-1.5">
					<span class="text-sm font-medium">{m.mon_up_slow_ms()}</span>
					<input class="input" type="number" min="50" max="60000" bind:value={form.slowMs} />
				</label>
			{/if}
			<label class="flex flex-col gap-1.5">
				<span class="text-sm font-medium">{m.mon_up_second()}</span>
				<select class="input" bind:value={form.secondEnvironmentId}>
					<option value="">{m.mon_up_second_none()}</option>
					{#each agents as a (a.id)}<option value={a.id}>{a.name}</option>{/each}
				</select>
			</label>
		</div>
		<Toggle
			checked={form.enabled ?? true}
			label={m.mon_up_enabled()}
			showLabel
			onchange={(on) => (form.enabled = on)}
		/>
		{#if isPlatformAdmin()}
			<div class="flex flex-col gap-1">
				<Toggle
					checked={form.allowInternal ?? false}
					label={m.mon_up_internal()}
					showLabel
					onchange={(on) => (form.allowInternal = on)}
				/>
				<span class="text-xs text-ink-faint">{m.mon_up_internal_hint()}</span>
			</div>
		{/if}
	</form>
	{#snippet footer()}
		<button type="button" class="btn btn-neutral" onclick={() => (open = false)}>
			{m.common_cancel()}
		</button>
		<button type="submit" form="uptime-form" class="btn btn-primary" disabled={busy}>
			{m.mon_save()}
		</button>
	{/snippet}
</Modal>
