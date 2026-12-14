<script lang="ts">
	import MiniSwitch from './MiniSwitch.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { m } from '#lib/i18n.ts';
	import { shortDate, type ProxySettings } from '#lib/proxy.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';

	let { settings = $bindable() }: { settings: ProxySettings } = $props();

	const uid = $props.id();
	const canManage = $derived(session.can('proxy:manage'));
	let email = $state('');
	let busy = $state(false);

	$effect(() => {
		email = settings.acme.email;
	});

	async function save(acme: ProxySettings['acme']) {
		if (busy) return;
		busy = true;
		try {
			settings = await call(api.PUT('/proxy/settings', { body: { acme } }));
			toasts.success(m.px_acme_saved());
		} catch (err) {
			toasts.error(errorMessage(err));
			email = settings.acme.email;
		} finally {
			busy = false;
		}
	}

	function saveEmail() {
		const v = email.trim();
		if (v === settings.acme.email) return;
		if (v && !/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(v)) {
			toasts.error(m.px_acme_email_invalid());
			return;
		}
		void save({ ...settings.acme, email: v });
	}
</script>

<section class="card flex flex-col gap-3.5 rounded-xl p-5" aria-labelledby="{uid}-h">
	<h2 id="{uid}-h" class="font-display text-base font-bold">{m.px_acme_title()}</h2>
	<label class="flex flex-col gap-1.5">
		<span class="text-xs font-semibold text-ink-muted">{m.px_acme_email()}</span>
		<input
			class="input"
			type="email"
			bind:value={email}
			disabled={!canManage}
			onblur={saveEmail}
			onkeydown={(e) => e.key === 'Enter' && saveEmail()}
			autocomplete="email"
		/>
		<span class="text-xs text-ink-muted">{m.px_acme_email_hint()}</span>
	</label>
	<div class="flex flex-col gap-2">
		<span id="{uid}-ch" class="text-xs font-semibold text-ink-muted">{m.px_acme_challenge()}</span>
		<div
			role="radiogroup"
			aria-labelledby="{uid}-ch"
			class="grid grid-cols-2 gap-0.5 rounded-[9px] bg-[#f1f3f7] p-[3px]"
		>
			{#each [['http01', 'HTTP-01'], ['dns01', 'DNS-01']] as const as [v, label] (v)}
				{@const on = settings.acme.defaultChallenge === v}
				<button
					type="button"
					role="radio"
					aria-checked={on}
					disabled={!canManage || busy}
					class="h-8 rounded-[7px] text-[13px] {on
						? 'bg-white font-semibold shadow-[0_1px_2px_rgba(16,24,40,.12)]'
						: 'font-medium text-ink-muted'}"
					onclick={() => !on && save({ ...settings.acme, defaultChallenge: v })}
				>
					{label}
				</button>
			{/each}
		</div>
		<span class="text-xs leading-normal text-ink-muted">{m.px_acme_challenge_hint()}</span>
	</div>
	<MiniSwitch
		checked={settings.acme.staging}
		title={m.px_acme_staging()}
		hint={m.px_acme_staging_hint()}
		disabled={!canManage || busy}
		onchange={(on) => save({ ...settings.acme, staging: on })}
	/>
	<dl
		class="grid grid-cols-[110px_minmax(0,1fr)] gap-x-2.5 gap-y-2 border-t border-line-soft pt-3 text-[13px]"
	>
		<dt class="text-ink-muted">{m.px_acme_account()}</dt>
		<dd>
			{settings.account === 'registered'
				? m.px_acme_account_registered({ date: shortDate(settings.accountRegisteredAt) })
				: m.px_acme_account_none()}
		</dd>
		<dt class="text-ink-muted">{m.px_acme_renewal()}</dt>
		<dd>{m.px_acme_renewal_value({ days: settings.renewDays })}</dd>
		<dt class="text-ink-muted">{m.px_acme_certs()}</dt>
		<dd>
			{settings.nextRenewal
				? m.px_acme_certs_next({
						count: settings.certificates,
						date: shortDate(settings.nextRenewal)
					})
				: settings.certificates}
		</dd>
	</dl>
	{#if settings.directoryUrl}
		<p class="text-xs break-all text-ink-muted">
			{m.px_acme_directory({ url: settings.directoryUrl })}
		</p>
	{/if}
</section>
