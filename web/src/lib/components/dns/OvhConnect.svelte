<script lang="ts">
	import { onMount } from 'svelte';
	import { page } from '$app/state';
	import Notice from '#lib/components/Notice.svelte';
	import DnsAccessFields from './DnsAccessFields.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import {
		providerLabel,
		type DnsAccessZone,
		type DnsTakeOverZone,
		type DnsZone
	} from '#lib/dns.ts';
	import { m } from '#lib/i18n.ts';
	import { session } from '#lib/session.svelte.ts';

	/**
	 * One OVH access for several zones: enter it (or use the one stored with a zone, ?zone=…),
	 * choose from the zones it sees, take them over.
	 */
	let known = $state<DnsZone[]>([]);
	let token = $state('');
	/** Zone whose stored access is used instead of `token`. */
	let source = $state('');
	let found = $state<DnsAccessZone[] | undefined>();
	let chosen = $state<string[]>([]);
	let assistant = $state(false);
	let results = $state<DnsTakeOverZone[] | undefined>();
	let busy = $state(false);
	let failure = $state('');

	const stored = $derived(
		known.find((z) => z.mode === 'provider' && z.provider === 'ovh' && z.hasToken && z.tokenOk)
	);
	const free = $derived((found ?? []).filter((z) => z.state !== 'authoritative'));
	const all = $derived(free.length > 0 && free.every((z) => chosen.includes(z.name)));
	const access = $derived(source ? { zoneId: source } : { provider: 'ovh' as const, token });

	onMount(async () => {
		known = await call(api.GET('/dns/zones')).catch(() => []);
		const id = page.url.searchParams.get('zone');
		if (id) await useStored(id);
	});

	async function useStored(id: string) {
		source = id;
		await list();
		if (!found) source = '';
	}

	async function list() {
		busy = true;
		failure = '';
		results = undefined;
		try {
			const r = await call(api.POST('/dns/access/zones', { body: access }));
			found = r.zones;
			// A new round starts without the permission; it is ticked on purpose each time.
			assistant = false;
			// Everything at OVH; a zone at another provider only when it is ticked on purpose.
			chosen = r.zones
				.filter(
					(z) => z.state === 'new' || (z.state === 'connected' && (z.provider ?? 'ovh') === 'ovh')
				)
				.map((z) => z.name);
		} catch (err) {
			found = undefined;
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}

	async function takeOver() {
		busy = true;
		failure = '';
		try {
			const r = await call(
				api.POST('/dns/access/zones/take-over', {
					body: { ...access, zones: chosen, ...(assistant ? { assistantNames: true } : {}) }
				})
			);
			results = r.zones;
			// From here on the stored access does; the entered one leaves the page.
			const kept = r.zones.find((z) => z.zone?.tokenOk)?.zone;
			if (kept) {
				source = kept.id;
				token = '';
			}
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}

	function restart() {
		found = results = undefined;
		source = token = failure = '';
	}

	function note(z: DnsAccessZone): string {
		if (z.state === 'authoritative') return m.dns_ovh_connect_auth();
		if (z.state === 'new') return m.dns_ovh_connect_new();
		return (z.provider ?? 'ovh') === 'ovh'
			? m.dns_ovh_connect_known()
			: m.dns_ovh_connect_other({ provider: providerLabel(z.provider) });
	}

	function outcome(r: DnsTakeOverZone): { tone: string; text: string } {
		if (r.result === 'skipped')
			return { tone: 'text-ink-muted', text: `${m.dns_ovh_connect_skipped()}: ${r.message ?? ''}` };
		if (r.zone?.tokenCheckedAt && !r.zone.tokenOk)
			return {
				tone: 'text-warning-ink',
				text: `${m.dns_ovh_connect_check_failed()}: ${r.zone.tokenInfo ?? ''}`
			};
		return {
			tone: 'text-success-ink',
			text: r.result === 'created' ? m.dns_ovh_connect_created() : m.dns_ovh_connect_updated()
		};
	}
</script>

{#if results}
	<section class="card flex flex-col gap-3 p-5" aria-labelledby="ovh-done">
		<h2 id="ovh-done" class="font-display text-lg font-bold">{m.dns_ovh_connect_done()}</h2>
		<ul class="divide-y divide-line-soft rounded-[10px] border border-line text-[13px]">
			{#each results as r (r.name)}
				{@const o = outcome(r)}
				<li class="flex flex-col gap-0.5 px-3.5 py-2.5">
					<span class="font-mono text-[13px] break-all">{r.name}</span>
					<span class="text-xs break-words {o.tone}">{o.text}</span>
				</li>
			{/each}
		</ul>
		<p class="text-[13px] text-ink-muted">{m.dns_ovh_connect_later()}</p>
		<div class="flex flex-wrap gap-2">
			<a href="/domains/dns" class="btn btn-primary">{m.dns_ovh_connect_back()}</a>
			<button type="button" class="btn btn-secondary" disabled={busy} onclick={list}>
				{m.dns_ovh_connect_again()}
			</button>
		</div>
		{#if failure}<Notice kind="error">{failure}</Notice>{/if}
	</section>
{:else if found}
	<section class="card flex flex-col gap-3.5 p-5" aria-labelledby="ovh-zones">
		<div class="flex flex-wrap items-center justify-between gap-2">
			<h2 id="ovh-zones" class="font-display text-lg font-bold">{m.dns_ovh_connect_zones()}</h2>
			<button
				type="button"
				class="text-xs font-semibold text-brand-blue"
				disabled={busy}
				onclick={restart}
			>
				{m.dns_ovh_connect_change()}
			</button>
		</div>
		{#if found.length === 0}
			<Notice kind="warning">{m.dns_ovh_connect_none()}</Notice>
		{:else}
			{#if free.length > 1}
				<label class="flex items-center gap-2.5 px-3.5 text-[13px] font-semibold">
					<input
						type="checkbox"
						class="size-4 accent-brand-blue"
						checked={all}
						disabled={busy}
						onchange={() => (chosen = all ? [] : free.map((z) => z.name))}
					/>
					{m.dns_ovh_connect_all()}
				</label>
			{/if}
			<ul
				class="max-h-[420px] divide-y divide-line-soft overflow-y-auto rounded-[10px] border border-line"
			>
				{#each found as z (z.name)}
					<li>
						<label class="flex items-start gap-2.5 px-3.5 py-2.5 text-[13px]">
							<input
								type="checkbox"
								class="mt-0.5 size-4 flex-none accent-brand-blue"
								value={z.name}
								bind:group={chosen}
								disabled={busy || z.state === 'authoritative'}
							/>
							<span class="min-w-0">
								<span class="block font-mono break-all">{z.name}</span>
								<span class="block text-xs text-ink-muted">{note(z)}</span>
							</span>
						</label>
					</li>
				{/each}
			</ul>
			{#if !session.view}
				<label class="flex items-start gap-2.5 rounded-[10px] bg-brand-light p-3.5 text-[13px]">
					<input
						type="checkbox"
						class="mt-0.5 size-4 flex-none accent-brand-blue"
						bind:checked={assistant}
						disabled={busy}
					/>
					<span>
						<b>{m.dns_ovh_connect_ai()}</b>
						<span class="block text-ink-muted">{m.dns_ovh_connect_ai_hint()}</span>
					</span>
				</label>
			{/if}
			{#if failure}<Notice kind="error">{failure}</Notice>{/if}
			<div class="flex flex-wrap items-center gap-x-3 gap-y-2">
				<button
					type="button"
					class="btn btn-primary"
					disabled={busy || chosen.length === 0}
					onclick={takeOver}
				>
					{chosen.length === 1
						? m.dns_ovh_connect_take_one()
						: m.dns_ovh_connect_take({ count: chosen.length })}
				</button>
				<span class="text-xs text-ink-muted">{m.dns_ovh_connect_no_records()}</span>
			</div>
		{/if}
	</section>
{:else}
	<form
		class="card flex flex-col gap-3.5 p-5"
		aria-labelledby="ovh-access"
		onsubmit={(e) => {
			e.preventDefault();
			if (token && !busy) void list();
		}}
	>
		<h2 id="ovh-access" class="font-display text-lg font-bold">{m.dns_ovh_connect_access()}</h2>
		{#if stored}
			<button
				type="button"
				class="btn btn-secondary h-auto min-h-10 self-start py-2 text-left break-all whitespace-normal"
				disabled={busy}
				onclick={() => stored && useStored(stored.id)}
			>
				{m.dns_ovh_connect_use_stored({ zone: stored.name })}
			</button>
		{/if}
		<DnsAccessFields provider="ovh" zone="" accountOnly disabled={busy} bind:value={token} />
		{#if failure}<Notice kind="error">{failure}</Notice>{/if}
		<button type="submit" class="btn btn-primary self-start" disabled={busy || !token}>
			{m.dns_ovh_connect_show()}
		</button>
	</form>
{/if}
