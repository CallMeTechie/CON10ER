<script lang="ts">
	import Modal from '#lib/components/Modal.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import Toggle from '#lib/components/Toggle.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { m } from '#lib/i18n.ts';
	import type { StatusPage, StatusPageInput, UptimeCheck } from '#lib/monitoring.ts';
	import { onOpen } from '#lib/dialog-open.svelte.ts';

	/** Create or edit a public status page: title, text, the checks shown with public names. */
	let {
		open = $bindable(false),
		statusPage,
		checks,
		onsaved
	}: {
		open?: boolean;
		statusPage?: StatusPage;
		checks: UptimeCheck[];
		onsaved: () => void;
	} = $props();

	let form = $state<StatusPageInput>({ title: '', entries: [], enabled: true });
	let failure = $state('');
	let busy = $state(false);

	onOpen(
		() => open,
		() => {
			failure = '';
			form = statusPage
				? {
						title: statusPage.title,
						description: statusPage.description,
						domain: statusPage.domain,
						stackId: statusPage.stackId,
						entries: statusPage.entries.map((e) => ({ ...e })),
						enabled: statusPage.enabled
					}
				: { title: '', description: '', entries: [], enabled: true };
		}
	);

	function toggle(c: UptimeCheck, on: boolean) {
		form.entries = on
			? [...form.entries, { checkId: c.id, label: c.name, description: '' }]
			: form.entries.filter((e) => e.checkId !== c.id);
	}

	async function save() {
		busy = true;
		try {
			if (statusPage) {
				await call(
					api.PATCH('/monitoring/status-pages/{pageId}', {
						params: { path: { pageId: statusPage.id } },
						body: form
					})
				);
			} else {
				await call(api.POST('/monitoring/status-pages', { body: form }));
			}
			open = false;
			onsaved();
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}
</script>

<Modal
	bind:open
	title={statusPage ? m.mon_sp_edit_title() : m.mon_sp_add_title()}
	description={m.mon_sp_dialog_desc()}
	size="lg"
>
	<form
		id="status-page-form"
		class="flex flex-col gap-4"
		onsubmit={(e) => {
			e.preventDefault();
			void save();
		}}
	>
		{#if failure}<Notice kind="error" title={m.mon_save_failed()}>{failure}</Notice>{/if}
		<label class="flex flex-col gap-1.5">
			<span class="text-sm font-medium">{m.mon_sp_title_label()}</span>
			<input class="input" bind:value={form.title} required maxlength="100" />
		</label>
		<label class="flex flex-col gap-1.5">
			<span class="text-sm font-medium">{m.mon_sp_desc_label()}</span>
			<input
				class="input"
				bind:value={form.description}
				maxlength="200"
				placeholder={m.mon_sp_desc_placeholder()}
			/>
		</label>
		<label class="flex flex-col gap-1.5">
			<span class="text-sm font-medium">{m.mon_sp_domain()}</span>
			<input class="input font-mono" bind:value={form.domain} placeholder="status.example.de" />
			<span class="text-xs text-ink-faint">{m.mon_sp_domain_hint()}</span>
		</label>
		<fieldset class="flex flex-col gap-2">
			<legend class="mb-1.5 text-sm font-medium">{m.mon_sp_services()}</legend>
			{#if !checks.length}<p class="text-sm text-ink-muted">{m.mon_sp_no_checks()}</p>{/if}
			{#each checks as c (c.id)}
				{@const entry = form.entries.find((e) => e.checkId === c.id)}
				<div class="flex flex-col gap-1.5 rounded-lg border border-line px-3 py-2">
					<label class="flex items-center gap-2 text-sm">
						<input
							type="checkbox"
							checked={!!entry}
							onchange={(e) => toggle(c, e.currentTarget.checked)}
						/>
						<b>{c.name}</b>
						<span class="font-mono text-xs text-ink-muted">{c.target}</span>
					</label>
					{#if entry}
						<div class="grid gap-2 sm:grid-cols-2">
							<input
								class="input h-8 text-[13px]"
								bind:value={entry.label}
								aria-label={m.mon_sp_public_name()}
								placeholder={m.mon_sp_public_name()}
								required
							/>
							<input
								class="input h-8 text-[13px]"
								bind:value={entry.description}
								aria-label={m.mon_sp_public_text()}
								placeholder={m.mon_sp_public_text()}
							/>
						</div>
					{/if}
				</div>
			{/each}
			<span class="text-xs text-ink-faint">{m.mon_sp_public_hint()}</span>
		</fieldset>
		<Toggle
			checked={form.enabled ?? true}
			label={m.mon_sp_enabled()}
			showLabel
			onchange={(on) => (form.enabled = on)}
		/>
	</form>
	{#snippet footer()}
		<button type="button" class="btn btn-neutral" onclick={() => (open = false)}>
			{m.common_cancel()}
		</button>
		<button type="submit" form="status-page-form" class="btn btn-primary" disabled={busy}>
			{m.mon_save()}
		</button>
	{/snippet}
</Modal>
