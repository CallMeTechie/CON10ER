<script lang="ts">
	import MiniSwitch from '#lib/components/domains/MiniSwitch.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { m } from '#lib/i18n.ts';
	import type { ProxySettings } from '#lib/proxy.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';

	/** "Standards für neue Routen": HTTPS redirect, HSTS and the WAF of GateControl. */
	let {
		settings,
		uiUrl,
		onchange
	}: { settings: ProxySettings; uiUrl?: string; onchange: () => void } = $props();
	const uid = $props.id();
	const canManage = $derived(session.can('proxy:manage'));
	let busy = $state(false);

	const wafUsable = $derived(!!settings.wafLicensed && !!settings.wafSupported);
	const wafHint = $derived(
		settings.wafLicensed === undefined
			? m.gc_def_waf_no_gc()
			: !settings.wafLicensed
				? m.gc_def_waf_license()
				: !settings.wafSupported
					? m.gc_def_waf_old()
					: m.gc_def_waf_hint()
	);

	async function set(patch: Partial<ProxySettings['defaults']>) {
		if (busy) return;
		busy = true;
		try {
			await call(
				api.PUT('/proxy/settings', { body: { defaults: { ...settings.defaults, ...patch } } })
			);
			toasts.success(m.gc_def_saved());
			onchange();
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			busy = false;
		}
	}
</script>

<section class="card flex flex-col gap-3 rounded-xl p-[18px]" aria-labelledby="{uid}-t">
	<h2 id="{uid}-t" class="font-display text-base font-bold">{m.gc_def_title()}</h2>
	<MiniSwitch
		checked={settings.defaults.redirectHttps}
		title={m.gc_def_redirect()}
		disabled={!canManage || busy}
		onchange={(on) => set({ redirectHttps: on })}
	/>
	<MiniSwitch
		checked={settings.defaults.hsts}
		title={m.gc_def_hsts()}
		disabled={!canManage || busy}
		onchange={(on) => set({ hsts: on })}
	/>
	<MiniSwitch
		checked={wafUsable && !!settings.defaults.waf}
		title={m.gc_def_waf()}
		hint={wafHint}
		disabled={!canManage || busy || !wafUsable}
		onchange={(on) => set({ waf: on })}
	/>
	<p class="border-t border-line-soft pt-2.5 text-xs leading-normal text-ink-muted">
		{m.gc_def_certs()}
		{#if settings.acme?.email}
			{m.gc_def_acme()} <span class="font-mono">{settings.acme.email}</span>
		{/if}
		{#if uiUrl}
			·
			<a
				href={uiUrl}
				target="_blank"
				rel="noopener noreferrer"
				class="text-brand-blue hover:underline"
			>
				{m.gc_def_change_in_gc()}
			</a>
		{/if}
	</p>
</section>
