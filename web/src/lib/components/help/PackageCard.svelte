<script lang="ts">
	import { Package, ShieldCheck } from '@lucide/svelte';
	import HelpCard from './HelpCard.svelte';
	import Modal from '../Modal.svelte';
	import Notice from '../Notice.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import type { components } from '../../api/schema';
	import { toasts } from '#lib/toast.svelte.ts';
	import { formatBytes, m } from '#lib/i18n.ts';

	// Support-Paket (0.6.0): a ZIP with what the vendor's support needs; the server removes
	// passwords, tokens, Tresor values and e-mail addresses, and writes it to the audit log.
	type Request = components['schemas']['SupportBundleRequest'];
	type Preview = components['schemas']['SupportBundlePreview'];

	let parts = $state<Request>({ logs: true, status: true, settings: true, inventory: false });
	let busy = $state(false);
	let failure = $state('');
	let preview = $state<Preview | undefined>();
	let previewOpen = $state(false);
	const nothing = $derived(!parts.logs && !parts.status && !parts.settings && !parts.inventory);

	const options: { key: keyof Request; label: () => string }[] = [
		{ key: 'logs', label: m.ia06_pkg_logs },
		{ key: 'status', label: m.ia06_pkg_status },
		{ key: 'settings', label: m.ia06_pkg_settings },
		{ key: 'inventory', label: m.ia06_pkg_inventory }
	];

	async function create() {
		busy = true;
		failure = '';
		try {
			const blob = (await call(
				api.POST('/support/bundle', { body: parts, parseAs: 'blob' })
			)) as unknown as Blob;
			const url = URL.createObjectURL(blob);
			const a = document.createElement('a');
			a.href = url;
			a.download = `con10er-support-${new Date().toISOString().slice(0, 10)}.zip`;
			a.className = 'hidden';
			document.body.append(a);
			a.click();
			a.remove();
			setTimeout(() => URL.revokeObjectURL(url), 1000);
			toasts.success(m.ia06_pkg_done());
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}

	async function show() {
		busy = true;
		failure = '';
		try {
			preview = await call(api.POST('/support/bundle/preview', { body: parts }));
			previewOpen = true;
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}
</script>

<HelpCard icon={Package} id="help-package" title={m.ia06_pkg_title()} text={m.ia06_pkg_text()}>
	<fieldset class="flex flex-col gap-2">
		<legend class="sr-only">{m.ia06_pkg_parts()}</legend>
		{#each options as o (o.key)}
			<label class="flex items-center gap-2 text-[13px]">
				<input type="checkbox" class="size-4 accent-brand-blue" bind:checked={parts[o.key]} />
				{o.label()}
			</label>
		{/each}
	</fieldset>
	<div
		class="flex items-start gap-2.5 rounded-[10px] border border-[#bfe8cf] bg-[#effaf3] p-3 text-[13px] leading-relaxed text-[#166534]"
	>
		<ShieldCheck class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
		<span>{m.ia06_pkg_redacted()}</span>
	</div>
	{#if failure}<Notice kind="error">{failure}</Notice>{/if}
	<div class="flex flex-wrap gap-2">
		<button type="button" class="btn btn-primary" disabled={busy || nothing} onclick={create}>
			<Package class="size-4" aria-hidden="true" />{m.ia06_pkg_create()}
		</button>
		<button type="button" class="btn btn-secondary" disabled={busy || nothing} onclick={show}>
			{m.ia06_pkg_view()}
		</button>
	</div>
</HelpCard>

<Modal bind:open={previewOpen} title={m.ia06_pkg_preview_title()} size="lg">
	{#if preview}
		<div class="flex flex-col gap-4">
			{#each preview.files as f (f.name)}
				<section class="flex flex-col gap-1.5">
					<h3 class="flex items-center gap-2 font-mono text-[13px] font-semibold">
						{f.name}
						<span class="font-sans text-xs font-normal text-ink-faint">{formatBytes(f.size)}</span>
					</h3>
					<pre
						class="max-h-64 overflow-auto rounded-md bg-term p-3 font-mono text-xs leading-relaxed whitespace-pre-wrap text-term-ink">{f.content ||
							m.ia06_pkg_empty_file()}</pre>
					{#if f.truncated}<p class="text-xs text-ink-faint">{m.ia06_pkg_truncated()}</p>{/if}
				</section>
			{/each}
		</div>
	{/if}
	{#snippet footer()}
		<button type="button" class="btn btn-secondary" onclick={() => (previewOpen = false)}>
			{m.common_close()}
		</button>
		<button type="button" class="btn btn-primary" disabled={busy} onclick={create}>
			<Package class="size-4" aria-hidden="true" />{m.ia06_pkg_create()}
		</button>
	{/snippet}
</Modal>
