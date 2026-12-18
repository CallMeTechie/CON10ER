<script lang="ts">
	import { m } from '#lib/i18n.ts';
	import {
		certServed,
		dayAndTime,
		fromLetsEncrypt,
		longDate,
		rateLimitHolds,
		type RouteCertificate
	} from '#lib/proxy.ts';

	// Certificate of a route in the route dialog: what is served, a paused or failed renewal in
	// plain words, the CA's own message behind "Details" and "Erneut versuchen" (disabled while
	// the CA's rate limit holds: asking earlier only fails again).
	let {
		cert,
		retrying = false,
		onretry
	}: { cert: RouteCertificate; retrying?: boolean; onretry: () => void } = $props();

	const served = $derived(certServed(cert));
	const limited = $derived(rateLimitHolds(cert));
	const next = $derived(cert.nextAttempt ? dayAndTime(cert.nextAttempt) : undefined);
	const note = $derived.by(() => {
		if (!cert.error) return '';
		if (cert.rateLimited && next) {
			const le = fromLetsEncrypt(cert);
			if (served) return le ? m.v06c_rd_paused_le(next) : m.v06c_rd_paused_ca(next);
			return le ? m.v06c_rd_issue_paused_le(next) : m.v06c_rd_issue_paused_ca(next);
		}
		const text = served ? m.v06c_rd_renew_failed({ error: cert.error }) : cert.error;
		return next ? `${text} – ${m.v06c_rd_next(next)}` : text;
	});
	const raw = $derived(cert.detail && cert.detail !== cert.error ? cert.detail : '');
	const showRetry = $derived(cert.status === 'failed' || !!cert.error);
</script>

{#if served || cert.status === 'failed'}
	<div class="flex flex-col gap-1 text-xs" role="status">
		<p
			class="flex items-center gap-1.5 font-semibold {served
				? 'text-success-ink'
				: 'text-danger-ink'}"
		>
			<span
				class="size-[7px] rounded-full {served ? 'bg-dot-ok' : 'bg-status-danger'}"
				aria-hidden="true"
			></span>
			{served ? m.v06c_rd_cert_valid({ date: longDate(cert.notAfter) }) : m.v06c_rd_cert_missing()}
		</p>
		{#if note}
			<p
				class="rounded-md px-2.5 py-1.5 leading-snug {served || limited
					? 'bg-[#fffbeb] text-[#92400e]'
					: 'bg-[#fef2f2] text-danger-ink'}"
			>
				{note}
				{#if showRetry}
					<button
						type="button"
						class="ml-1 font-semibold text-brand-blue disabled:cursor-not-allowed disabled:text-ink-faint"
						disabled={retrying || limited}
						title={limited && next ? m.v06c_rd_retry_blocked(next) : undefined}
						onclick={onretry}
					>
						{m.gc_rd_cert_retry()}
					</button>
				{/if}
			</p>
		{/if}
		{#if raw}
			<details class="text-[11px] text-ink-muted">
				<summary class="cursor-pointer select-none hover:text-ink">{m.v06c_rd_details()}</summary>
				<span class="mt-0.5 block font-mono break-words">{raw}</span>
			</details>
		{/if}
	</div>
{/if}
