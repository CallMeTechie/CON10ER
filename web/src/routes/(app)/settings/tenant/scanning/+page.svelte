<script lang="ts">
	import Notice from '#lib/components/Notice.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import { useBreadcrumbs } from '#lib/breadcrumbs.svelte.ts';
	import { scannerLabel } from '#lib/jobs.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';

	// Scanner of the active tenant (0.7.2), if the operator allows tenants their own choice.
	type Settings = components['schemas']['TenantScanSettings'];
	type Choice = '' | 'grype' | 'trivy';

	useBreadcrumbs(() => [{ label: m.scanset_title() }]);

	let data = $state<Settings | undefined>();
	let failure = $state('');
	let busy = $state(false);
	let choice = $state<Choice>('');

	$effect(() => {
		call(api.GET('/settings/scanning/tenant'))
			.then((d) => {
				data = d;
				choice = d.scanner;
				failure = '';
			})
			.catch((err) => (failure = errorMessage(err)));
	});

	const editable = $derived(!!data?.allowed && !!data?.canEdit);
	const options = $derived<{ id: Choice; title: string; text: string }[]>([
		{
			id: '',
			title: m.scanset_tenant_server({ scanner: scannerLabel(data?.serverDefault) }),
			text: m.scanset_tenant_server_desc()
		},
		{ id: 'grype', title: 'Grype', text: m.scanset_grype_desc() },
		{ id: 'trivy', title: 'Trivy', text: m.scanset_trivy_desc() }
	]);

	async function save(e: SubmitEvent) {
		e.preventDefault();
		busy = true;
		try {
			data = await call(api.PUT('/settings/scanning/tenant', { body: { scanner: choice } }));
			choice = data.scanner;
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
	<PageHeader title={m.scanset_title()} subtitle={m.scanset_tenant_subtitle()} />
	{#if failure}
		<Notice kind="error" title={m.scanset_load_failed()}>{failure}</Notice>
	{:else if !data}
		<Spinner label={m.common_loading()} />
	{:else}
		{#if !data.allowed}
			<Notice kind="info">
				{m.scanset_tenant_not_allowed({ scanner: scannerLabel(data.serverDefault) })}
			</Notice>
		{:else if !data.canEdit}
			<Notice kind="info">{m.scanset_tenant_readonly()}</Notice>
		{/if}
		<form class="card flex max-w-3xl flex-col gap-4 p-5" onsubmit={save}>
			<fieldset class="flex flex-col gap-2" disabled={!editable}>
				<legend class="mb-2 text-sm font-semibold">{m.scanset_tenant_choice()}</legend>
				{#each options as o (o.id)}
					<label
						class="flex items-start gap-3 rounded-lg border px-3 py-2.5 {editable
							? 'cursor-pointer'
							: 'cursor-not-allowed opacity-60'} {choice === o.id
							? 'border-brand-blue bg-select'
							: 'border-line'}"
					>
						<input
							type="radio"
							name="scan-tenant"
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
			<p class="text-sm">
				{m.scanset_tenant_effective({ scanner: scannerLabel(data.effective) })}
			</p>
			<p class="text-xs text-ink-muted">{m.scanset_tenant_host_hint()}</p>
			{#if editable}
				<div>
					<button type="submit" class="btn btn-primary" disabled={busy || choice === data.scanner}>
						{m.common_save()}
					</button>
				</div>
			{/if}
		</form>
	{/if}
</div>
