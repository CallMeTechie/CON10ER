<script lang="ts">
	import Notice from '#lib/components/Notice.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import Toggle from '#lib/components/Toggle.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { scannerLabel } from '#lib/jobs.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';

	// Server default of the vulnerability scanner (0.7.2) and whether tenants may choose their own.
	type Settings = components['schemas']['ScanSettings'];
	type Choice = '' | 'grype' | 'trivy';

	useBreadcrumbs(() => [{ label: m.scanset_title() }]);

	let data = $state<Settings | undefined>();
	let failure = $state('');
	let busy = $state(false);
	let choice = $state<Choice>('');
	let tenantOverride = $state(false);

	function fill(d: Settings) {
		data = d;
		choice = d.configured ? d.defaultScanner : '';
		tenantOverride = d.tenantOverride;
	}

	$effect(() => {
		call(api.GET('/settings/scanning'))
			.then((d) => {
				fill(d);
				failure = '';
			})
			.catch((err) => (failure = errorMessage(err)));
	});

	const dirty = $derived(
		!!data &&
			(choice !== (data.configured ? data.defaultScanner : '') ||
				tenantOverride !== data.tenantOverride)
	);

	const options = $derived<{ id: Choice; title: string; text: string }[]>([
		{ id: 'grype', title: 'Grype', text: m.scanset_grype_desc() },
		{ id: 'trivy', title: 'Trivy', text: m.scanset_trivy_desc() },
		{
			id: '',
			title: m.scanset_opt_env({ scanner: scannerLabel(data?.envDefault) }),
			text: m.scanset_opt_env_desc()
		}
	]);

	async function save(e: SubmitEvent) {
		e.preventDefault();
		busy = true;
		try {
			fill(
				await call(
					api.PUT('/settings/scanning', { body: { defaultScanner: choice, tenantOverride } })
				)
			);
			toasts.success(m.scanset_saved());
		} catch (err) {
			toasts.error(m.scanset_save_failed(), errorMessage(err));
		} finally {
			busy = false;
		}
	}
</script>

<svelte:head><title>{m.scanset_title()} · CON10ER</title></svelte:head>

<div class="flex flex-col gap-5">
	<PageHeader title={m.scanset_title()} subtitle={m.scanset_subtitle()} />
	{#if failure}
		<Notice kind="error" title={m.scanset_load_failed()}>{failure}</Notice>
	{:else if !data}
		<Spinner label={m.common_loading()} />
	{:else}
		<form class="card flex max-w-3xl flex-col gap-5 p-5" onsubmit={save}>
			<fieldset class="flex flex-col gap-2">
				<legend class="mb-2 text-sm font-semibold">{m.scanset_default()}</legend>
				{#each options as o (o.id)}
					<label
						class="flex cursor-pointer items-start gap-3 rounded-lg border px-3 py-2.5 {choice ===
						o.id
							? 'border-brand-blue bg-select'
							: 'border-line hover:border-line-strong'}"
					>
						<input
							type="radio"
							name="scan-default"
							value={o.id}
							bind:group={choice}
							class="mt-0.5 size-4 accent-brand-blue"
						/>
						<span>
							<span class="block text-[13px] font-semibold">{o.title}</span>
							<span class="block text-xs text-ink-muted">{o.text}</span>
						</span>
					</label>
				{/each}
			</fieldset>

			<div class="flex flex-col gap-1.5 border-t border-line pt-4">
				<Toggle
					checked={tenantOverride}
					label={m.scanset_tenant_override()}
					showLabel
					onchange={(on) => (tenantOverride = on)}
				/>
				<p class="pl-11 text-xs text-ink-muted">{m.scanset_tenant_override_hint()}</p>
			</div>

			<div class="flex flex-col gap-2 border-t border-line pt-4">
				<h2 class="text-sm font-semibold">{m.scanset_images()}</h2>
				<dl class="grid gap-x-6 gap-y-1 text-xs sm:grid-cols-[auto_1fr]">
					<dt class="text-ink-muted">Grype</dt>
					<dd class="font-mono break-all">{data.grypeImage}</dd>
					<dt class="text-ink-muted">Trivy</dt>
					<dd class="font-mono break-all">{data.trivyImage}</dd>
				</dl>
				<p class="text-xs text-ink-muted">{m.scanset_images_hint()}</p>
				<p class="text-xs text-ink-muted">{m.scanset_order()}</p>
			</div>

			<div>
				<button type="submit" class="btn btn-primary" disabled={busy || !dirty}>
					{m.common_save()}
				</button>
			</div>
		</form>
	{/if}
</div>
