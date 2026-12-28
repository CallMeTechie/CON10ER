<script lang="ts">
	import { Eye, EyeOff, KeyRound } from '@lucide/svelte';
	import CopyButton from '../CopyButton.svelte';
	import StatusChip from '../StatusChip.svelte';
	import { ApiFailure, api, call, errorMessage, type StackEntry } from '#lib/api/client.ts';
	import { appText } from '#lib/apps.ts';
	import type { DnsEntry } from '#lib/assistantaccess.ts';
	import { stackHref } from '#lib/stacks.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';

	/**
	 * "Zugang" in the card of a finished plan: address, login and DNS records of the stack it
	 * set up. CON10ER shows this itself; the model never gets a password. Revealed values
	 * live only in this component and are gone when the card closes.
	 */
	let { stackId, dns = [] }: { stackId: string; dns?: DnsEntry[] } = $props();
	const id = $props.id();

	let entry = $state<StackEntry | undefined>();
	let shown = $state<Record<string, string>>({});
	let busy = $state('');

	$effect(() => {
		const path = { stackId };
		let gone = false;
		let wait = 4000;
		let timer: ReturnType<typeof setTimeout> | undefined;
		async function ask() {
			try {
				const e = await call(api.GET('/stacks/{stackId}/entry', { params: { path } }));
				if (gone) return;
				entry = e;
				if (e.state !== 'starting' && e.state !== 'certificate') return;
			} catch (err) {
				// Deleted since or not visible to this person: nothing to show.
				if (gone || (err instanceof ApiFailure && err.status < 500)) return;
			}
			// Less and less often: a card may stay open for long.
			timer = setTimeout(ask, wait);
			wait = Math.min(wait * 1.5, 60_000);
		}
		void ask();
		return () => {
			gone = true;
			clearTimeout(timer);
			shown = {};
		};
	});

	const secrets = $derived(entry?.secrets ?? []);
	const chip = $derived.by(() => {
		switch (entry?.state) {
			case 'ready':
				return { tone: 'ok', label: m.asst_access_ready() } as const;
			case 'starting':
				return { tone: 'info', label: m.asst_access_starting() } as const;
			case 'certificate':
				return { tone: 'warn', label: m.asst_access_certificate() } as const;
			case 'stopped':
				return { tone: 'neutral', label: m.asst_access_stopped() } as const;
			default:
				return undefined;
		}
	});

	/** Asks for one value (audited on the server). */
	async function reveal(name: string): Promise<string | undefined> {
		busy = name;
		try {
			const v = await call(
				api.POST('/stacks/{stackId}/secrets/{name}/reveal', { params: { path: { stackId, name } } })
			);
			return v.value;
		} catch (err) {
			toasts.error(m.dock_secret_reveal_failed(), errorMessage(err));
		} finally {
			busy = '';
		}
	}
	async function toggle(name: string) {
		if (name in shown) {
			delete shown[name];
			return;
		}
		const v = await reveal(name);
		if (v !== undefined) shown[name] = v;
	}
	const copyBtn =
		'inline-flex h-7 flex-none items-center gap-1 rounded-md border border-line-strong bg-card px-2 text-xs font-semibold whitespace-nowrap text-brand-blue hover:bg-page';
</script>

{#if entry && (entry.url || entry.firstLogin || secrets.length || dns.length)}
	<section
		class="flex flex-col gap-2.5 border-t border-line bg-[#f4f7fc] px-4 py-3 text-[13px]"
		aria-labelledby="{id}-h"
		data-testid="access-box"
	>
		<div class="flex flex-wrap items-center gap-2">
			<KeyRound class="size-4 text-brand-blue" aria-hidden="true" />
			<h4 id="{id}-h" class="font-semibold">{m.asst_access_title()}</h4>
			<a
				href={stackHref(stackId)}
				class="min-w-0 truncate text-xs font-semibold text-brand-blue hover:underline"
			>
				{entry.appName ?? m.cloud_notice_open()}
			</a>
			{#if chip}
				<span class="ml-auto"><StatusChip small tone={chip.tone} label={chip.label} /></span>
			{/if}
		</div>
		<dl class="grid grid-cols-[auto_minmax(0,1fr)] items-center gap-x-4 gap-y-1.5">
			{#if entry.url}
				<dt class="text-ink-muted">{m.asst_access_address()}</dt>
				<dd>
					<a
						href={entry.url}
						target="_blank"
						rel="noopener"
						class="font-semibold break-all text-brand-blue hover:underline"
					>
						{entry.url}
					</a>
				</dd>
			{/if}
			{#if entry.firstLogin}
				<dt class="text-ink-muted">{m.appsetup_user()}</dt>
				<dd class="font-mono break-all select-all">{entry.firstLogin.user}</dd>
				<dt class="text-ink-muted">{m.appsetup_password()}</dt>
				<dd class="font-mono break-all select-all">{entry.firstLogin.password}</dd>
			{/if}
			{#if entry.loginUser}
				<dt class="text-ink-muted">{m.appsetup_user()}</dt>
				<dd class="font-mono break-all select-all">{entry.loginUser}</dd>
			{/if}
			{#each secrets as s (s.name)}
				{@const label = appText(s.label) || s.name}
				{@const value = shown[s.name]}
				<dt class="break-words text-ink-muted" title={s.name}>{label}</dt>
				<dd class="flex items-center gap-1.5">
					{#if s.canReveal}
						<span class="min-w-0 font-mono break-all" data-testid="access-secret">
							{value ?? '••••••••'}
						</span>
						<button
							type="button"
							class="grid size-7 flex-none place-items-center rounded text-brand-blue hover:bg-white disabled:opacity-40"
							aria-label={value === undefined
								? m.asst_access_show({ name: label })
								: m.asst_access_hide({ name: label })}
							aria-pressed={value !== undefined}
							disabled={busy === s.name}
							onclick={() => void toggle(s.name)}
						>
							{#if value === undefined}<Eye class="size-4" />{:else}<EyeOff class="size-4" />{/if}
						</button>
						<CopyButton
							text={async () => shown[s.name] ?? (await reveal(s.name))}
							name={m.asst_access_copy({ name: label })}
							class={copyBtn}
						/>
					{:else}
						<span class="font-mono text-xs break-all">{s.name}</span>
					{/if}
				</dd>
			{/each}
		</dl>
		{#if secrets.some((s) => !s.canReveal)}
			<p class="text-xs text-ink-muted">{m.asst_access_no_right()}</p>
		{/if}
		{#if entry.setup === 'pending'}
			<p class="text-xs text-ink-muted">
				{entry.firstLogin ? m.asst_access_first() : m.asst_access_setup()}
			</p>
		{/if}
		{#if entry.protected}
			<p class="text-xs text-ink-muted">{m.entry_protected()}</p>
		{/if}
		{#if dns.length}
			<div class="border-t border-line pt-2.5" data-testid="access-dns">
				<p class="mb-1 text-xs text-ink-muted">{m.asst_access_dns()}</p>
				<ul class="flex flex-col gap-0.5 font-mono text-xs">
					{#each dns as r (`${r.name} ${r.type} ${r.value}`)}
						<li class="flex flex-wrap gap-x-3">
							<span class="break-all">{r.name}</span><b class="font-semibold">{r.type}</b>
							<span class="break-all">{r.value}</span>
						</li>
					{/each}
				</ul>
			</div>
		{/if}
	</section>
{/if}
