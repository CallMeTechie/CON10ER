<script lang="ts">
	import Modal from '#lib/components/Modal.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import { api, call, errorMessage, type ModuleFinding } from '#lib/api/client.ts';
	import { onOpen } from '#lib/dialog-open.svelte.ts';
	import { dateInputValue } from '#lib/scanpolicies.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';

	/**
	 * Exception for a finding of a module, or a false alarm of the secret scan: always with a
	 * reason and an end date, written to the audit log. Never offered to the assistant.
	 */
	let {
		open = $bindable(false),
		finding,
		falsePositive = false,
		onsaved
	}: {
		open?: boolean;
		finding: ModuleFinding | undefined;
		falsePositive?: boolean;
		onsaved?: () => void;
	} = $props();

	const uid = $props.id();
	let reason = $state('');
	let expires = $state('');
	let serviceOnly = $state(true);
	let busy = $state(false);
	let failure = $state('');

	const inDays = (n: number) => {
		const d = new Date();
		d.setDate(d.getDate() + n);
		return dateInputValue(d);
	};

	onOpen(
		() => open,
		() => {
			reason = '';
			expires = inDays(falsePositive ? 365 : 90);
			serviceOnly = true;
			failure = '';
		}
	);

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		if (!finding) return;
		if (!reason.trim() || !expires) {
			failure = m.scan2_exception_required();
			return;
		}
		busy = true;
		failure = '';
		try {
			const module = finding.module as 'config' | 'secrets' | 'host' | 'kubernetes';
			await call(
				api.POST('/scan-exceptions', {
					body: {
						module,
						vulnId: module === 'secrets' ? finding.fingerprint : finding.ruleId,
						image: finding.targetId,
						package:
							(module === 'config' || module === 'kubernetes') && serviceOnly && finding.service
								? finding.service
								: undefined,
						severity: finding.severity.toUpperCase(),
						reason: reason.trim(),
						expiresAt: new Date(`${expires}T23:59:59`).toISOString(),
						falsePositive: falsePositive || undefined
					}
				})
			);
			toasts.success(falsePositive ? m.sm_fp_saved() : m.sm_exc_saved());
			open = false;
			onsaved?.();
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}
</script>

<Modal
	bind:open
	title={falsePositive ? m.sm_fp_title() : m.sm_exc_title()}
	description={m.sm_exc_text()}
	size="md"
>
	<form id="{uid}-form" class="flex flex-col gap-4" onsubmit={submit} novalidate>
		{#if failure}<Notice kind="error">{failure}</Notice>{/if}
		{#if finding}
			<div class="rounded-lg border border-line-soft bg-[#f8fafc] px-3 py-2.5 text-sm">
				<b>{finding.title}</b>
				<div class="mt-0.5 text-xs text-ink-faint">
					<span class="font-mono">{finding.ruleId}</span> · {finding.targetName}{finding.service
						? ' · ' + finding.service
						: ''}
				</div>
			</div>
			{#if (finding.module === 'config' || finding.module === 'kubernetes') && finding.service}
				<label class="flex items-center gap-2 text-sm">
					<input type="checkbox" bind:checked={serviceOnly} />
					{m.sm_exc_service_only({ service: finding.service })}
				</label>
			{/if}
		{/if}
		<label class="flex flex-col gap-1.5 text-sm">
			<span class="font-medium">{m.scan2_col_reason()}</span>
			<textarea
				class="input h-20 resize-y py-2"
				bind:value={reason}
				maxlength={1000}
				required
				placeholder={m.scan2_field_reason_placeholder()}></textarea>
		</label>
		<label class="flex flex-col gap-1.5 text-sm">
			<span class="font-medium">{m.scan2_col_expires()}</span>
			<input class="input w-48" type="date" bind:value={expires} min={inDays(1)} required />
		</label>
	</form>
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>
			{m.common_cancel()}
		</button>
		<button type="submit" form="{uid}-form" class="btn btn-primary" disabled={busy}>
			{m.common_save()}
		</button>
	{/snippet}
</Modal>
