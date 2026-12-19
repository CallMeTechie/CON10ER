<script lang="ts">
	import { IGNORE_MANAGERS, secretField } from '#lib/autofill.ts';
	import GcBadge from './GcBadge.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { handbookHref } from '#lib/handbook.ts';
	import { m } from '#lib/i18n.ts';
	import { gcHandbook, usageText } from '#lib/gatecontrol.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';

	/** Empty state of the tab: what GateControl is for and the form to connect. */
	let { onchange }: { onchange: () => void } = $props();
	const uid = $props.id();
	const canManage = $derived(session.can('proxy:manage'));

	let url = $state('https://');
	let token = $state('');
	let name = $state('');
	let busy = $state(false);
	let error = $state('');
	let tested = $state<string | undefined>();

	const ready = $derived(/^https?:\/\/[^/]+/.test(url.trim()) && token.trim().length > 0);

	async function test() {
		busy = true;
		error = '';
		tested = undefined;
		try {
			const r = await call(
				api.POST('/gatecontrol/test', { body: { url: url.trim(), token: token.trim() } })
			);
			if (!r.ok) error = r.error ?? m.gc_test_failed();
			else
				tested = [
					m.gc_test_ok({ ms: r.latencyMs }),
					r.gatecontrolVersion
						? m.gc_version_value({ version: r.gatecontrolVersion, level: r.apiLevel ?? 0 })
						: '',
					r.license ? `${m.gc_license_http()}: ${usageText(r.license.httpRoutes)}` : ''
				]
					.filter(Boolean)
					.join(' · ');
		} catch (err) {
			error = errorMessage(err);
		} finally {
			busy = false;
		}
	}

	async function connect(e: SubmitEvent) {
		e.preventDefault();
		if (!ready || busy) return;
		busy = true;
		error = '';
		try {
			await call(
				api.POST('/gatecontrol/connect', {
					body: { url: url.trim(), token: token.trim(), name: name.trim() || undefined }
				})
			);
			toasts.success(m.gc_connected_toast());
			onchange();
		} catch (err) {
			error = errorMessage(err);
		} finally {
			busy = false;
		}
	}
</script>

<section class="card flex flex-col gap-4 rounded-xl p-5" aria-labelledby="{uid}-t">
	<div class="flex flex-wrap items-center justify-between gap-3">
		<span class="flex items-center gap-2.5">
			<h2 id="{uid}-t" class="font-display text-base font-bold">{m.gcb_connection()}</h2>
			<GcBadge label={m.gc_optional()} />
		</span>
		<span
			class="inline-flex items-center gap-1.5 rounded-full bg-chip-neutral px-2.5 py-1 text-[11px] font-bold tracking-[.04em] whitespace-nowrap text-ink-muted uppercase"
		>
			<span class="size-1.5 rounded-full bg-dot-neutral" aria-hidden="true"></span>
			{m.gc_conn_none()}
		</span>
	</div>
	<p class="text-[13px] leading-relaxed text-ink-muted">{m.gc_empty_text()}</p>
	<ol class="flex list-decimal flex-col gap-1 pl-5 text-[13px] leading-relaxed">
		<li>{m.gc_empty_step1()}</li>
		<li>{m.gc_empty_step2()}</li>
		<li>{m.gc_empty_step3()}</li>
	</ol>
	{#if canManage}
		<form class="flex flex-col gap-3" onsubmit={connect} novalidate>
			<div class="grid gap-3 sm:grid-cols-2">
				<label class="flex min-w-0 flex-col gap-1.5">
					<span class="text-xs font-semibold text-ink-muted">{m.gc_server_url()}</span>
					<input
						class="input h-10 font-mono text-[13px]"
						bind:value={url}
						placeholder="https://gc.example.de"
						autocomplete="off"
						{...IGNORE_MANAGERS}
						spellcheck="false"
					/>
				</label>
				<label class="flex min-w-0 flex-col gap-1.5">
					<span class="text-xs font-semibold text-ink-muted">{m.gc_token()}</span>
					<input
						class="input h-10 font-mono text-[13px]"
						bind:value={token}
						placeholder="gc_…"
						{...secretField('gatecontrol-token')}
					/>
				</label>
			</div>
			<label class="flex flex-col gap-1.5 sm:w-1/2">
				<span class="text-xs font-semibold text-ink-muted">{m.gc_install_name()}</span>
				<input class="input h-10" bind:value={name} placeholder={m.gc_install_name_placeholder()} />
			</label>
			{#if error}<p class="text-[13px] text-danger-ink" role="alert">{error}</p>{/if}
			{#if tested}<p class="text-[13px] text-success-ink" role="status">{tested}</p>{/if}
			<div class="flex flex-wrap gap-2">
				<button
					type="button"
					class="btn btn-secondary h-9 text-[13px]"
					disabled={!ready || busy}
					onclick={test}
				>
					{m.gc_test()}
				</button>
				<button type="submit" class="btn btn-primary h-9 text-[13px]" disabled={!ready || busy}>
					{m.gc_connect()}
				</button>
				<a
					href={handbookHref(gcHandbook.connect + '#token')}
					class="self-center text-[13px] font-semibold text-brand-blue"
				>
					{m.gc_empty_token_help()}
				</a>
			</div>
		</form>
	{:else}
		<p class="text-[13px] text-ink-muted">{m.gc_empty_no_permission()}</p>
	{/if}
</section>
