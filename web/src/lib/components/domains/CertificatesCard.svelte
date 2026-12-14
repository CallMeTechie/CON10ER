<script lang="ts">
	import { RefreshCw } from '@lucide/svelte';
	import DotLabel from './DotLabel.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { m } from '#lib/i18n.ts';
	import { daysLeft, shortDate, type DotTone, type ProxyCertificate } from '#lib/proxy.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';

	/** Certificates of all proxies with "Neu ausstellen" (M27), below the zones of "DNS & Zertifikate". */
	let { certs, onchange }: { certs: ProxyCertificate[]; onchange: () => void } = $props();

	const uid = $props.id();
	const canRenew = (envId: string) => session.canEnv('proxy:manage', envId);

	async function renew(c: ProxyCertificate) {
		try {
			await call(
				api.POST('/environments/{envId}/proxy/certificates/{name}/renew', {
					params: { path: { envId: c.environmentId, name: c.name } }
				})
			);
			toasts.success(m.px_cert_renew_started({ name: c.name }));
			onchange();
		} catch (err) {
			toasts.error(errorMessage(err));
		}
	}

	function view(c: ProxyCertificate): { tone: DotTone; label: string; detail: string } {
		switch (c.status) {
			case 'valid':
				return {
					tone: 'ok',
					label: m.px_cert_valid(),
					detail: m.px_cert_until({ date: shortDate(c.notAfter) })
				};
			case 'expiring':
				return {
					tone: 'warn',
					label: m.px_cert_expiring({ days: daysLeft(c.notAfter) }),
					detail: c.error ? m.px_cert_renew_failed() : ''
				};
			case 'failed':
				return { tone: 'error', label: m.px_cert_failed(), detail: c.error ?? '' };
			default:
				return { tone: 'neutral', label: m.px_cert_pending(), detail: m.px_cert_pending_detail() };
		}
	}
</script>

<section class="card overflow-x-auto rounded-xl" aria-labelledby="{uid}-certs">
	<h2 id="{uid}-certs" class="px-5 pt-4 pb-2 font-display text-base font-bold">
		{m.px_certs_title()}
	</h2>
	<table class="data-table">
		<caption class="sr-only">{m.px_certs_caption()}</caption>
		<thead>
			<tr>
				<th scope="col">{m.px_col_hostname()}</th>
				<th scope="col">{m.px_col_cert()}</th>
				<th scope="col">{m.px_col_host()}</th>
				<th scope="col"><span class="sr-only">{m.px_cert_renew()}</span></th>
			</tr>
		</thead>
		<tbody>
			{#each certs as c (c.environmentId + c.name)}
				{@const v = view(c)}
				<tr>
					<td>
						<span class="font-mono text-[13px] break-all">{c.name}</span>
						{#if c.challenge}<span class="ml-1 text-xs text-ink-muted">
								{c.challenge === 'dns01' ? 'DNS-01' : 'HTTP-01'}
							</span>{/if}
					</td>
					<td><DotLabel tone={v.tone} label={v.label} detail={v.detail} /></td>
					<td class="text-[13px]">{c.environmentName}</td>
					<td class="w-12 text-right">
						{#if canRenew(c.environmentId)}
							<button
								type="button"
								class="btn-ghost grid size-8 place-items-center rounded-md"
								aria-label={m.px_cert_renew_label({ name: c.name })}
								title={m.px_cert_renew()}
								onclick={() => renew(c)}
							>
								<RefreshCw class="size-4" aria-hidden="true" />
							</button>
						{/if}
					</td>
				</tr>
			{/each}
		</tbody>
	</table>
</section>
