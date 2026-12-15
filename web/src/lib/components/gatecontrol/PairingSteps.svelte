<script lang="ts">
	import { Check, X } from '@lucide/svelte';
	import { m } from '#lib/i18n.ts';
	import { modeLabel, type GatewayDetail, type GatewayStep } from '#lib/gatecontrol.ts';

	/** Live progress of the pairing (GatewayDetail.steps) as in step 3 of the wizard. */
	let {
		detail,
		installation,
		image
	}: { detail: GatewayDetail; installation: string; image: string } = $props();

	const g = $derived(detail.gateway);
	const steps = $derived(detail.steps.filter((s) => s.state !== 'skipped'));

	function title(s: GatewayStep): string {
		const done = s.state === 'done';
		const port = g.endpointPort ?? 8443;
		switch (s.id) {
			case 'created':
				return done ? m.gc_step_created_done() : m.gc_step_created();
			case 'code':
				return done ? m.gc_step_code_done() : m.gc_step_code();
			case 'container':
				return done ? m.gc_step_container_done() : m.gc_step_container();
			case 'port':
				return done ? m.gc_step_port_done({ port }) : m.gc_step_port({ port });
			case 'certificate':
				return done
					? m.gc_step_cert_done()
					: s.state === 'running'
						? m.gc_step_cert_running()
						: m.gc_step_cert();
			default:
				return done ? m.gc_step_networks_done() : m.gc_step_networks();
		}
	}
	function stateText(s: GatewayStep): string {
		switch (s.state) {
			case 'done':
				return m.gc_step_state_done();
			case 'failed':
				return m.gc_step_state_failed();
			case 'running':
				return m.gc_step_state_running();
			default:
				return m.gc_step_state_pending();
		}
	}
	function sub(s: GatewayStep): string {
		if (s.state === 'failed') return s.detail ?? '';
		switch (s.id) {
			case 'created':
				return m.gc_step_created_detail({ installation, mode: modeLabel(g.mode) });
			case 'code':
				return m.gc_step_code_detail();
			case 'container':
				return '';
			case 'port':
				return m.gc_step_port_detail();
			case 'certificate':
				return m.gc_step_cert_detail({ host: g.environmentName });
			default:
				return s.detail || m.gc_step_networks_none();
		}
	}
</script>

<ul class="flex flex-col">
	{#each steps as s (s.id)}
		<li class="flex items-start gap-3 border-t border-line-soft px-3.5 py-2.5 first:border-t-0">
			<span class="mt-0.5 grid size-5 flex-none place-items-center" aria-hidden="true">
				{#if s.state === 'done'}
					<span class="grid size-5 place-items-center rounded-full bg-chip-ok text-success-ink">
						<Check class="size-3" strokeWidth={3} />
					</span>
				{:else if s.state === 'failed'}
					<span class="grid size-5 place-items-center rounded-full bg-chip-error text-danger-ink">
						<X class="size-3" strokeWidth={3} />
					</span>
				{:else if s.state === 'running'}
					<span class="spin size-[18px] rounded-full border-2 border-line border-t-brand-blue"
					></span>
				{:else}
					<span class="size-[18px] rounded-full border-2 border-line"></span>
				{/if}
			</span>
			<span class="flex min-w-0 flex-col gap-0.5">
				<b class="text-[13.5px] {s.state === 'failed' ? 'text-danger-ink' : ''}">{title(s)}</b>
				<span
					class="text-xs break-words {s.state === 'failed' ? 'text-danger-ink' : 'text-ink-muted'}"
				>
					{#if s.id === 'container' && s.state !== 'failed'}
						<span class="font-mono">{image}</span> · {m.gc_step_container_detail()}
					{:else}
						{sub(s)}
					{/if}
				</span>
			</span>
			<span class="sr-only">{stateText(s)}</span>
		</li>
	{/each}
</ul>

<style>
	.spin {
		animation: spin 0.9s linear infinite;
	}
	@keyframes spin {
		to {
			transform: rotate(360deg);
		}
	}
	@media (prefers-reduced-motion: reduce) {
		.spin {
			animation: none;
		}
	}
</style>
