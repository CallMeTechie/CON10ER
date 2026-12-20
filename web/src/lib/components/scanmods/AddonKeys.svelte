<script lang="ts">
	import { KeyRound, Plus, Trash2 } from '@lucide/svelte';
	import Modal from '#lib/components/Modal.svelte';
	import ModuleIcon from '#lib/components/scanmods/ModuleIcon.svelte';
	import { api, call, errorMessage, type ScanModuleAdmin } from '#lib/api/client.ts';
	import { plainField } from '#lib/autofill.ts';
	import { moduleName } from '#lib/scanmods.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { formatDateTime, m } from '#lib/i18n.ts';

	// Add-on licences of the scanner modules (0.9.0): each module can also be bought as a
	// separate add-on in ACTIV.8 (own key CNSS/CNSC/CNSH/CNSB/CNSK/CNSE). CON10ER sends the keys along
	// with its licence key; modules of the plan appear here as "in der Lizenz enthalten".
	let { data, onchange }: { data: ScanModuleAdmin; onchange: (d: ScanModuleAdmin) => void } =
		$props();

	type Addon = ScanModuleAdmin['addons'][number];

	let key = $state('');
	let busy = $state(false);
	let addError = $state('');
	let removeOpen = $state(false);
	let removing = $state<Addon | undefined>();

	async function add(e: SubmitEvent) {
		e.preventDefault();
		if (!key.trim()) return;
		busy = true;
		addError = '';
		try {
			const d = await call(
				api.POST('/scan-modules/admin/addon-keys', { body: { key: key.trim() } })
			);
			onchange(d);
			toasts.success(m.sm_addon_added());
			key = '';
		} catch (err) {
			addError = errorMessage(err);
		} finally {
			busy = false;
		}
	}

	function askRemove(a: Addon) {
		removing = a;
		removeOpen = true;
	}

	async function remove() {
		if (!removing?.keyId) return;
		busy = true;
		try {
			const d = await call(
				api.DELETE('/scan-modules/admin/addon-keys/{keyId}', {
					params: { path: { keyId: removing.keyId } }
				})
			);
			onchange(d);
			if (d.warning) toasts.error(m.sm_addon_removed(), d.warning);
			else toasts.success(m.sm_addon_removed());
			removeOpen = false;
		} catch (err) {
			toasts.error(m.sm_addon_remove_failed(), errorMessage(err));
		} finally {
			busy = false;
		}
	}

	const sourceLabel = (a: Addon) =>
		a.source === 'plan'
			? m.sm_addon_src_plan()
			: a.source === 'lifetime'
				? m.sm_addon_src_lifetime()
				: m.sm_addon_src_key();
	const quotaLabel = (a: Addon) =>
		a.quota === -1 ? m.sm_set_unlimited() : a.quota > 0 ? m.sm_addon_quota({ n: a.quota }) : '–';
</script>

<section class="card flex flex-col overflow-hidden">
	<div class="flex flex-wrap items-baseline gap-3 px-4 py-3">
		<h2 class="flex items-center gap-2 text-base font-bold whitespace-nowrap">
			<KeyRound class="size-4 text-brand-blue" aria-hidden="true" />{m.sm_addon_title()}
		</h2>
		<span class="text-xs text-ink-muted">{m.sm_addon_sub()}</span>
	</div>
	{#if data.addonKeysAvailable}
		<form class="flex flex-wrap items-center gap-2 border-t border-line px-4 py-3" onsubmit={add}>
			<label class="sr-only" for="scan-addon-key">{m.sm_addon_key()}</label>
			<input
				id="scan-addon-key"
				class="input h-8 w-[300px] font-mono text-[12.5px] uppercase"
				placeholder="CNSS-XXXX-XXXX-XXXX-XXXX"
				bind:value={key}
				disabled={busy}
				{...plainField('scan-addon-key')}
			/>
			<button type="submit" class="btn btn-primary btn-sm" disabled={busy || !key.trim()}>
				<Plus class="size-3.5" aria-hidden="true" />{m.sm_addon_add()}
			</button>
			<span class="text-xs text-ink-faint">{m.sm_addon_key_hint()}</span>
			{#if addError}
				<p class="w-full text-xs text-danger-ink" role="alert">{addError}</p>
			{/if}
		</form>
	{:else}
		<p class="border-t border-line px-4 py-3 text-xs text-ink-muted">
			{m.sm_addon_need_licence()}
			<a href="/settings/server/license" class="font-semibold text-brand-blue underline">
				{m.sm_addon_to_licence()}
			</a>
		</p>
	{/if}
	{#if data.addons.length}
		<table class="w-full text-[13px]">
			<caption class="sr-only">{m.sm_addon_title()}</caption>
			<thead>
				<tr
					class="border-y border-line bg-[#fafbfd] text-left text-[11px] font-semibold tracking-[.06em] text-ink-muted uppercase"
				>
					<th scope="col" class="px-4 py-2">{m.sm_set_col_module()}</th>
					<th scope="col" class="px-2.5 py-2">{m.sm_addon_col_source()}</th>
					<th scope="col" class="px-2.5 py-2">{m.sm_addon_col_status()}</th>
					<th scope="col" class="px-2.5 py-2">{m.sm_addon_col_quota()}</th>
					<th scope="col" class="px-2.5 py-2">{m.sm_addon_col_until()}</th>
					<th scope="col" class="px-4 py-2">
						<span class="sr-only">{m.sm_addon_col_actions()}</span>
					</th>
				</tr>
			</thead>
			<tbody>
				{#each data.addons as a, i (a.keyId ?? a.slug + i)}
					<tr class="border-b border-line-soft">
						<td class="px-4 py-2 whitespace-nowrap">
							<span class="flex items-center gap-2">
								<ModuleIcon module={a.module} size={20} locked={!a.active} />
								<b>{moduleName(a.module)}</b>
							</span>
						</td>
						<td class="px-2.5 py-2">
							<span class="flex flex-col">
								<span>{sourceLabel(a)}</span>
								{#if a.keyMasked}<span class="font-mono text-xs text-ink-faint">
										{a.keyMasked}
									</span>{/if}
							</span>
						</td>
						<td class="px-2.5 py-2">
							{#if a.active}
								<span
									class="rounded-full bg-chip-ok px-2 py-px text-[10px] font-bold whitespace-nowrap text-success-ink uppercase"
								>
									{m.sm_addon_active()}
								</span>
							{:else}
								<span class="flex flex-col gap-0.5">
									<span
										class="w-fit rounded-full bg-chip-neutral px-2 py-px text-[10px] font-bold whitespace-nowrap text-ink-muted uppercase"
									>
										{m.sm_addon_inactive()}
									</span>
									{#if a.errorText}<span class="text-xs text-ink-muted">{a.errorText}</span>{/if}
								</span>
							{/if}
						</td>
						<td class="px-2.5 py-2 whitespace-nowrap">
							{a.source === 'plan' ? '–' : quotaLabel(a)}
						</td>
						<td class="px-2.5 py-2 whitespace-nowrap text-ink-muted">
							{a.validUntil ? formatDateTime(a.validUntil) : '–'}
						</td>
						<td class="px-4 py-2 text-right">
							{#if a.keyId}
								<button
									type="button"
									class="btn btn-ghost btn-sm"
									disabled={busy}
									onclick={() => askRemove(a)}
									aria-label={m.sm_addon_remove_label({ key: a.keyMasked ?? '' })}
								>
									<Trash2 class="size-3.5" aria-hidden="true" />
								</button>
							{/if}
						</td>
					</tr>
				{/each}
			</tbody>
		</table>
	{/if}
</section>

<Modal bind:open={removeOpen} title={m.sm_addon_remove_title()} size="sm">
	<p class="text-sm text-ink-muted">
		{m.sm_addon_remove_text({ key: removing?.keyMasked ?? '' })}
	</p>
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (removeOpen = false)}>
			{m.common_cancel()}
		</button>
		<button type="button" class="btn btn-danger" disabled={busy} onclick={remove}>
			{m.sm_addon_remove()}
		</button>
	{/snippet}
</Modal>
