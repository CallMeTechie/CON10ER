<script lang="ts">
	import { Trash2 } from '@lucide/svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { m } from '#lib/i18n.ts';
	import type { AcmeDnsProvider } from '#lib/proxy.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';

	/**
	 * DNS-01 credentials stored directly for the proxies (API or assistant), outside the
	 * zones of the DNS module. Shown only while there are some.
	 */
	let { providers, onchange }: { providers: AcmeDnsProvider[]; onchange: () => void } = $props();

	const uid = $props.id();
	const canManage = $derived(session.can('proxy:manage'));

	async function remove(p: AcmeDnsProvider) {
		try {
			await call(
				api.DELETE('/proxy/dns-providers/{providerId}', { params: { path: { providerId: p.id } } })
			);
			toasts.success(m.px_dnsprov_removed({ zone: p.zone }));
			onchange();
		} catch (err) {
			toasts.error(errorMessage(err));
		}
	}
</script>

<section class="card flex flex-col gap-3 rounded-xl p-5" aria-labelledby="{uid}-prov">
	<h2 id="{uid}-prov" class="font-display text-base font-bold">{m.px_dnsprov_title()}</h2>
	<p class="text-[13px] leading-relaxed text-ink-muted">{m.px_dnsprov_extra_hint()}</p>
	{#each providers as p (p.id)}
		<div
			class="flex items-center justify-between gap-3 rounded-lg border border-line px-3 py-2 text-[13px]"
		>
			<span class="flex flex-col">
				<b class="font-mono">{p.zone}</b>
				<span class="text-xs text-ink-muted">
					{p.provider} · {m.px_dnsprov_stored({ vars: p.variables.join(', ') })}
				</span>
			</span>
			{#if canManage}
				<button
					type="button"
					class="btn-ghost grid size-8 place-items-center rounded-md text-danger-ink"
					aria-label={m.px_dnsprov_remove({ zone: p.zone })}
					title={m.px_dnsprov_remove({ zone: p.zone })}
					onclick={() => remove(p)}
				>
					<Trash2 class="size-4" aria-hidden="true" />
				</button>
			{/if}
		</div>
	{/each}
</section>
