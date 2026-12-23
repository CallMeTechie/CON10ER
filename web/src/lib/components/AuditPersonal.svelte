<script lang="ts">
	import { onDestroy } from 'svelte';
	import { Eye, EyeOff, Trash2 } from '@lucide/svelte';
	import ConfirmDialog from '#lib/components/ConfirmDialog.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import { formatDateTime, formatNumber, m } from '#lib/i18n.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';

	/**
	 * Personal data in the audit log: how long it stays (whole server, platform
	 * administrators) and deleting that of single deleted users for good.
	 */
	let { scope }: { scope: 'tenant' | 'server' } = $props();

	type Person = components['schemas']['AuditPerson'];
	let data = $state<components['schemas']['AuditPersonalOverview'] | undefined>();
	let failure = $state('');
	let names = $state<Record<string, string>>({});
	let revealing = $state(false);
	const shown = $derived(Object.keys(names).length > 0);
	const canErase = $derived(session.can('user:manage'));

	async function load() {
		failure = '';
		try {
			data = await call(api.GET('/audit/personal', { params: { query: { scope } } }));
			limited = data.retentionDays > 0;
			if (limited) days = data.retentionDays;
		} catch (err) {
			failure = errorMessage(err);
		}
	}
	$effect(() => void load());
	onDestroy(() => (names = {}));

	async function reveal() {
		if (shown) {
			names = {};
			return;
		}
		revealing = true;
		try {
			const res = await call(
				api.POST('/audit/reveal', {
					body: { people: (data?.people ?? []).map((p) => p.id), scope }
				})
			);
			names = Object.fromEntries(res.people.map((p) => [p.id, p.name]));
		} catch (err) {
			toasts.error(m.audit_reveal_failed(), errorMessage(err));
		} finally {
			revealing = false;
		}
	}

	let limited = $state(false);
	let days = $state(180);
	let saving = $state(false);
	let confirmLimit = $state(false);
	const wanted = $derived(limited ? days : 0);
	const validDays = $derived(!limited || (Number.isInteger(days) && days >= 1 && days <= 36500));

	function submitLimit(e: SubmitEvent) {
		e.preventDefault();
		if (!validDays) return;
		if (wanted > 0) confirmLimit = true;
		else void saveLimit();
	}
	async function saveLimit() {
		saving = true;
		try {
			await call(api.PUT('/audit/personal/retention', { body: { days: wanted } }));
			confirmLimit = false;
			toasts.success(m.audit_limit_saved());
			await load();
		} catch (err) {
			toasts.error(m.audit_limit_failed(), errorMessage(err));
		} finally {
			saving = false;
		}
	}

	let target = $state<Person | undefined>();
	let confirmErase = $state(false);
	let erasing = $state(false);
	async function erase() {
		if (!target) return;
		erasing = true;
		try {
			await call(api.POST('/audit/personal/erase', { body: { userId: target.id, scope } }));
			confirmErase = false;
			names = {};
			toasts.success(m.audit_erase_done());
			await load();
		} catch (err) {
			toasts.error(m.audit_erase_failed(), errorMessage(err));
		} finally {
			erasing = false;
		}
	}
</script>

{#if failure}
	<Notice kind="error" title={m.audit_load_failed()}>{failure}</Notice>
{:else if !data}
	<Spinner label={m.common_loading()} />
{:else}
	{#if data.converting}
		<Notice kind="info" title={m.audit_converting_title()}>
			{data.toConvert
				? m.audit_converting_progress({
						done: formatNumber(data.converted ?? 0),
						total: formatNumber(data.toConvert)
					})
				: m.audit_converting()}
		</Notice>
	{/if}

	{#if data.canSetRetention && scope === 'server'}
		<section class="card p-5" aria-labelledby="audit-limit">
			<h2 id="audit-limit" class="font-display text-base font-bold">{m.audit_limit_title()}</h2>
			<p class="mt-1 text-sm text-ink-muted">{m.audit_limit_text()}</p>
			<form class="mt-4 flex flex-col gap-3" onsubmit={submitLimit}>
				<label class="flex items-center gap-2.5 text-sm">
					<input type="checkbox" class="size-4" bind:checked={limited} />{m.audit_limit_on()}
				</label>
				{#if limited}
					<label class="flex flex-wrap items-center gap-2 text-sm">
						<span class="font-medium">{m.audit_limit_days()}</span>
						<input
							type="number"
							class="input w-28"
							min="1"
							max="36500"
							required
							bind:value={days}
						/>
					</label>
				{/if}
				<div>
					<button
						type="submit"
						class="btn btn-primary"
						disabled={saving || !validDays || wanted === data.retentionDays}
					>
						{m.common_save()}
					</button>
				</div>
			</form>
		</section>
	{:else if data.retentionDays > 0}
		<Notice kind="info" title={m.audit_limit_title()}>
			{m.audit_limit_active({ days: formatNumber(data.retentionDays) })}
		</Notice>
	{/if}

	<section class="card p-5" aria-labelledby="audit-people">
		<div class="flex flex-wrap items-start justify-between gap-3">
			<div class="min-w-0 flex-1 basis-60">
				<h2 id="audit-people" class="font-display text-base font-bold">{m.audit_people_title()}</h2>
				<p class="mt-1 text-sm text-ink-muted">{m.audit_people_text()}</p>
			</div>
			{#if data.people.length}
				<button
					type="button"
					class="btn btn-secondary btn-sm"
					aria-pressed={shown}
					disabled={revealing}
					onclick={reveal}
				>
					{#if shown}<EyeOff class="size-4" aria-hidden="true" />{:else}<Eye
							class="size-4"
							aria-hidden="true"
						/>{/if}
					{shown ? m.audit_people_hide() : m.audit_people_reveal()}
				</button>
			{/if}
		</div>
		<ul class="mt-3 divide-y divide-line-soft">
			{#each data.people as p (p.id)}
				<li class="flex flex-wrap items-center gap-x-4 gap-y-2 py-3 text-sm">
					<span class="min-w-0 flex-1 basis-52">
						<span class="block font-semibold break-words">{names[p.id] ?? p.name}</span>
						<span class="block text-xs text-ink-muted">
							{m.audit_people_events({ count: formatNumber(p.events) })} · {m.audit_people_last({
								when: formatDateTime(p.lastAt)
							})}
						</span>
						<span class="block font-mono text-xs break-all text-ink-faint">{p.id}</span>
					</span>
					{#if canErase}
						<button
							type="button"
							class="btn btn-danger btn-sm"
							aria-label={m.audit_erase_label({ name: names[p.id] ?? p.name })}
							onclick={() => {
								target = p;
								confirmErase = true;
							}}
						>
							<Trash2 class="size-4" aria-hidden="true" />{m.audit_erase()}
						</button>
					{/if}
				</li>
			{:else}
				<li class="py-3 text-sm text-ink-muted">{m.audit_people_empty()}</li>
			{/each}
		</ul>
	</section>
{/if}

<ConfirmDialog
	bind:open={confirmErase}
	title={m.audit_erase_title()}
	description={m.audit_erase_text({
		name: target ? (names[target.id] ?? target.name) : '',
		count: formatNumber(target?.events ?? 0)
	})}
	confirmLabel={m.audit_erase_confirm()}
	danger
	busy={erasing}
	onconfirm={erase}
/>
<ConfirmDialog
	bind:open={confirmLimit}
	title={m.audit_limit_confirm_title()}
	description={m.audit_limit_confirm_text({ days: formatNumber(days) })}
	confirmLabel={m.audit_limit_confirm()}
	danger
	busy={saving}
	onconfirm={saveLimit}
/>
