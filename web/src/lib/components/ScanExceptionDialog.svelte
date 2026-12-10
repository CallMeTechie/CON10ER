<script lang="ts">
	import { untrack } from 'svelte';
	import Modal from './Modal.svelte';
	import Notice from './Notice.svelte';
	import {
		api,
		call,
		errorMessage,
		type ScanException,
		type ScanExceptionInput
	} from '#lib/api/client.ts';
	import { dateInputValue } from '#lib/scanpolicies.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';

	let {
		open = $bindable(false),
		exception,
		preset,
		extend = false,
		onsaved
	}: {
		open?: boolean;
		/** Edit this exception; otherwise a new one is created. */
		exception?: ScanException;
		/** Values for a new exception, e.g. from a blocked deploy. */
		preset?: Partial<ScanExceptionInput>;
		/** Edit with the expiry moved 90 days on ("Verlängern"). */
		extend?: boolean;
		onsaved: (x: ScanException) => void;
	} = $props();

	const uid = $props.id();
	let vulnId = $state('');
	let severity = $state('');
	let image = $state('');
	let pkg = $state('');
	let reason = $state('');
	let expires = $state('');
	let busy = $state(false);
	let failure = $state('');

	const inDays = (n: number, from = new Date()) => {
		const d = new Date(from);
		d.setDate(d.getDate() + n);
		return dateInputValue(d);
	};

	$effect(() => {
		if (!open) return;
		untrack(() => {
			const x = exception;
			const p = preset ?? {};
			vulnId = x?.vulnId ?? p.vulnId ?? '';
			severity = (x?.severity ?? p.severity ?? '').toUpperCase();
			image = x?.image ?? p.image ?? '';
			pkg = x?.package ?? p.package ?? '';
			reason = x?.reason ?? p.reason ?? '';
			if (x) {
				const base = new Date(Math.max(Date.now(), new Date(x.expiresAt).getTime()));
				expires = extend ? inDays(90, base) : dateInputValue(new Date(x.expiresAt));
			} else {
				expires = inDays(90);
			}
			failure = '';
		});
	});

	const minDate = $derived(inDays(1));

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		if (!vulnId.trim() || !image.trim() || !reason.trim() || !expires) {
			failure = m.scan2_exception_required();
			return;
		}
		busy = true;
		failure = '';
		try {
			// End of the chosen day in local time.
			const at = new Date(`${expires}T23:59:59`);
			const body: ScanExceptionInput = {
				vulnId: vulnId.trim(),
				image: image.trim(),
				package: pkg.trim() || undefined,
				severity: severity || undefined,
				reason: reason.trim(),
				expiresAt: at.toISOString()
			};
			const saved = exception
				? await call(
						api.PUT('/scan-exceptions/{exceptionId}', {
							params: { path: { exceptionId: exception.id } },
							body
						})
					)
				: await call(api.POST('/scan-exceptions', { body }));
			toasts.success(m.scan2_exception_saved({ id: saved.vulnId }));
			open = false;
			onsaved(saved);
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}
</script>

<Modal
	bind:open
	title={exception
		? m.scan2_exception_edit_title({ id: exception.vulnId })
		: m.scan2_exception_new_title()}
	description={m.scan2_exceptions_text()}
	size="md"
>
	<form id="{uid}-form" class="flex flex-col gap-4" onsubmit={submit} novalidate>
		{#if failure}<Notice kind="error">{failure}</Notice>{/if}
		<div class="grid grid-cols-[minmax(0,1fr)_140px] gap-3">
			<label class="flex flex-col gap-1.5 text-sm">
				<span class="font-medium">{m.scan2_col_cve()}</span>
				<input
					class="input font-mono"
					bind:value={vulnId}
					readonly={!!exception}
					required
					placeholder="CVE-2025-12345"
					autocomplete="off"
				/>
			</label>
			<label class="flex flex-col gap-1.5 text-sm">
				<span class="font-medium">{m.scan2_field_severity()}</span>
				<select class="input" bind:value={severity} disabled={!!exception}>
					<option value="">–</option>
					{#each ['CRITICAL', 'HIGH', 'MEDIUM', 'LOW'] as s (s)}
						<option value={s}>{s}</option>
					{/each}
				</select>
			</label>
		</div>
		<label class="flex flex-col gap-1.5 text-sm">
			<span class="font-medium">{m.scan2_col_image()}</span>
			<input
				class="input font-mono"
				bind:value={image}
				readonly={!!exception}
				required
				placeholder="ghcr.io/acme/shop-api:2.14"
				autocomplete="off"
				aria-describedby="{uid}-image-hint"
			/>
			<span id="{uid}-image-hint" class="text-xs text-ink-faint">{m.scan2_field_image_hint()}</span>
		</label>
		<label class="flex flex-col gap-1.5 text-sm">
			<span class="font-medium">{m.scan2_field_package()}</span>
			<input class="input font-mono" bind:value={pkg} autocomplete="off" />
		</label>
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
			<input class="input w-48" type="date" bind:value={expires} min={minDate} required />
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
