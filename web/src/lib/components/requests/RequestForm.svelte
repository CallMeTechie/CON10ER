<script lang="ts">
	import { goto } from '$app/navigation';
	import { Archive, Ellipsis, Eye, Layers, LockKeyhole, Plus, X } from '@lucide/svelte';
	import type { Component } from 'svelte';
	import LevelIcon from '../settings/LevelIcon.svelte';
	import Notice from '../Notice.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import type { components } from '../../api/schema';
	import { meCloud } from '#lib/cloud.svelte.ts';
	import { formatBytes, m } from '#lib/i18n.ts';
	import { LEVELS } from '#lib/settings-nav.ts';
	import {
		lastPage,
		levelColour,
		topicLabel,
		TOPICS,
		type SupportRoute,
		type Topic
	} from '#lib/supportrequests.ts';
	import { toasts } from '#lib/toast.svelte.ts';

	// "Neue Anfrage" (0.6.0): topic, subject, what it is about, message, urgency, attachments
	// and, if wanted, what the person sees right now (page, version, last errors).
	let { route, oncreated }: { route?: SupportRoute; oncreated?: () => void } = $props();

	type Ref = components['schemas']['SupportRequestRef'];
	const MAX_FILE = 10 * 1024 * 1024;

	let topic = $state<Topic | undefined>();
	let subject = $state('');
	let text = $state('');
	let urgency = $state<'low' | 'normal' | 'high'>('normal');
	let refs = $state<Ref[]>([]);
	let files = $state<File[]>([]);
	let withContext = $state(true);
	let busy = $state(false);
	let failure = $state('');
	let adding = $state(false);
	let refType = $state<Ref['type']>('stack');
	let refName = $state('');
	let fileInput: HTMLInputElement | undefined = $state();
	const id = $props.id();
	const now = new Date();

	const first = $derived(route?.levels.find((l) => l.current));
	const page = lastPage();

	// What the person looked at last suggests what the request is about.
	$effect.pre(() => {
		const p = page?.path ?? '';
		const stack = /^\/stacks\/([^/]+)/.exec(p);
		if (stack && refs.length === 0) refs = [{ type: 'stack', name: decodeURIComponent(stack[1]!) }];
	});

	const topicIcon: Record<Topic, Component<{ class?: string; 'aria-hidden'?: 'true' }>> = {
		access: LockKeyhole,
		containers: Layers,
		backups: Archive,
		other: Ellipsis
	};
	const refLabel = (r: Ref) =>
		({
			stack: m.sr06_ref_stack,
			container: m.sr06_ref_container,
			backup_job: m.sr06_ref_backup_job,
			host: m.sr06_ref_host,
			domain: m.sr06_ref_domain,
			other: m.sr06_ref_other
		})[r.type]({ name: r.name });

	function addRef() {
		const name = refName.trim();
		if (name && refs.length < 10) refs = [...refs, { type: refType, name }];
		refName = '';
		adding = false;
	}

	function pick(e: Event) {
		const list = (e.currentTarget as HTMLInputElement).files;
		if (!list) return;
		for (const f of Array.from(list)) {
			if (f.size > MAX_FILE) {
				toasts.error(m.sr06_file_too_big({ name: f.name }));
				continue;
			}
			files = [...files, f];
		}
		(e.currentTarget as HTMLInputElement).value = '';
	}

	function reset() {
		topic = undefined;
		subject = text = '';
		urgency = 'normal';
		refs = [];
		files = [];
		failure = '';
	}

	async function send(e: SubmitEvent) {
		e.preventDefault();
		if (!subject.trim() || !text.trim()) return;
		busy = true;
		failure = '';
		try {
			const created = await call(
				api.POST('/support/requests', {
					body: {
						subject: subject.trim(),
						text: text.trim(),
						topic: topic ?? 'other',
						urgency,
						refs,
						context: withContext
							? {
									page: page?.path,
									pageTitle: page?.title,
									errors: toasts.recentErrors.slice(-5)
								}
							: undefined
					}
				})
			);
			const msg = created.messages[0]?.id;
			for (const f of files) {
				await call(
					api.POST('/support/requests/{number}/files', {
						params: {
							path: { number: String(created.number) },
							query: { name: f.name, messageId: msg }
						},
						body: f as unknown as string,
						bodySerializer: (b: unknown) => b as Blob,
						headers: { 'Content-Type': 'application/octet-stream' }
					})
				);
			}
			toasts.success(m.sr06_sent({ number: created.number }));
			reset();
			oncreated?.();
			await goto(`/help/requests/${created.number}`);
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}
</script>

<form class="card flex flex-col gap-4 px-6 py-[22px]" onsubmit={send}>
	<div class="flex items-center justify-between gap-3">
		<h2 class="font-display text-lg font-bold">{m.sr06_new_title()}</h2>
		<span class="text-xs text-ink-faint">
			{new Intl.DateTimeFormat(m.vb06_locale(), {
				weekday: 'short',
				day: '2-digit',
				month: '2-digit'
			}).format(now)} · {new Intl.DateTimeFormat(m.vb06_locale(), { timeStyle: 'short' }).format(
				now
			)}
		</span>
	</div>
	{#if first}
		{@const lv = LEVELS[levelColour(first.level)]}
		<div
			class="flex flex-wrap items-center gap-3 rounded-[10px] border px-3.5 py-3 {lv.bg} {lv.line}"
		>
			<span class="w-7 text-xs font-semibold text-ink-muted">{m.sr06_to()}</span>
			<span
				class="inline-flex items-center gap-[7px] rounded-full border bg-white/60 py-1 pr-2.5 pl-1.5 text-[12.5px] font-semibold {lv.line} {lv.text}"
			>
				<LevelIcon level={levelColour(first.level)} size="sm" />
				{first.level === 'tenant'
					? m.sr06_admins_of({ tenant: first.name })
					: first.level === 'server'
						? meCloud()
							? m.cloud_sr06_operator()
							: m.sr06_operator()
						: first.name}
			</span>
			{#if first.people.length}
				<span class="text-[13px] text-ink-muted">{first.people.join(', ')}</span>
			{/if}
		</div>
	{/if}

	<div class="flex flex-col gap-2">
		<span class="text-xs font-semibold text-ink-muted">{m.sr06_topic_q()}</span>
		<div class="flex flex-wrap gap-2" role="radiogroup" aria-label={m.sr06_topic_q()}>
			{#each TOPICS as t (t)}
				{@const Icon = topicIcon[t]}
				<button
					type="button"
					role="radio"
					aria-checked={topic === t}
					class="inline-flex h-9 items-center gap-2 rounded-[9px] px-3 text-[13.5px] font-semibold {topic ===
					t
						? 'border-2 border-brand-blue bg-[#f4f7fc] text-brand-blue'
						: 'border border-line-kbd text-ink hover:bg-line-soft'}"
					onclick={() => (topic = t)}
				>
					<Icon class="size-3.5" aria-hidden="true" />{topicLabel(t)}
				</button>
			{/each}
		</div>
	</div>

	<label class="flex flex-col gap-1.5">
		<span class="text-xs font-semibold text-ink-muted">{m.sr06_subject()}</span>
		<input class="input" bind:value={subject} maxlength="200" required />
	</label>

	<div class="flex flex-col gap-1.5">
		<span class="text-xs font-semibold text-ink-muted">
			{m.sr06_refs()} <span class="font-medium text-ink-faint">{m.sr06_optional()}</span>
		</span>
		<div class="flex flex-wrap items-center gap-2">
			{#each refs as r, i (i)}
				<span
					class="inline-flex h-[30px] items-center gap-1.5 rounded-full border border-select-line bg-select px-2.5 text-[12.5px] font-semibold text-brand-blue"
				>
					{refLabel(r)}
					<button
						type="button"
						class="rounded-full hover:bg-white"
						aria-label={m.sr06_ref_remove({ name: r.name })}
						onclick={() => (refs = refs.filter((_, j) => j !== i))}
					>
						<X class="size-3.5" aria-hidden="true" />
					</button>
				</span>
			{/each}
			{#if adding}
				<span class="inline-flex items-center gap-1.5">
					<select
						class="input h-[30px]! w-auto! py-0 text-[12.5px]"
						bind:value={refType}
						aria-label={m.sr06_ref_type()}
					>
						<option value="stack">{m.sr06_reft_stack()}</option>
						<option value="container">{m.sr06_reft_container()}</option>
						<option value="backup_job">{m.sr06_reft_backup_job()}</option>
						<option value="host">{m.sr06_reft_host()}</option>
						<option value="domain">{m.sr06_reft_domain()}</option>
						<option value="other">{m.sr06_reft_other()}</option>
					</select>
					<input
						class="input h-[30px]! w-44! text-[12.5px]"
						bind:value={refName}
						maxlength="200"
						aria-label={m.sr06_ref_name()}
						onkeydown={(e) => {
							if (e.key === 'Enter') {
								e.preventDefault();
								addRef();
							}
						}}
					/>
					<button type="button" class="btn btn-secondary btn-sm h-[30px]!" onclick={addRef}>
						{m.sr06_add_ok()}
					</button>
				</span>
			{:else}
				<button
					type="button"
					class="inline-flex h-[30px] items-center gap-1.5 rounded-full border border-line-kbd bg-white px-2.5 text-[12.5px] font-semibold text-ink hover:bg-line-soft"
					onclick={() => (adding = true)}
				>
					<Plus class="size-3" aria-hidden="true" />{m.sr06_add()}
				</button>
			{/if}
		</div>
		<span class="text-xs text-ink-faint">{m.sr06_refs_hint()}</span>
	</div>

	<label class="flex flex-col gap-1.5">
		<span class="text-xs font-semibold text-ink-muted">{m.sr06_message()}</span>
		<textarea
			class="input h-auto! min-h-24 rounded-[10px] border-line-strong px-3.5 py-3 text-[13.5px] leading-relaxed"
			bind:value={text}
			maxlength="20000"
			rows="4"
			required></textarea>
	</label>

	<div class="flex flex-col gap-2">
		<span class="text-xs font-semibold text-ink-muted" id="{id}-urg">{m.sr06_urgency_q()}</span>
		<div
			class="inline-flex gap-0.5 self-start rounded-[9px] border border-line bg-[#f1f3f7] p-[3px]"
			role="radiogroup"
			aria-labelledby="{id}-urg"
		>
			{#each [['low', m.sr06_urgency_low()], ['normal', m.sr06_urgency_normal()], ['high', m.sr06_urgency_high()]] as [v, label] (v)}
				<button
					type="button"
					role="radio"
					aria-checked={urgency === v}
					class="rounded-[7px] px-3.5 py-1.5 text-[13px] {urgency === v
						? 'bg-white font-semibold text-ink shadow-sm'
						: 'font-medium text-ink-muted'}"
					onclick={() => (urgency = v as typeof urgency)}
				>
					{label}
				</button>
			{/each}
		</div>
	</div>

	<div class="flex flex-col gap-2">
		<span class="text-xs font-semibold text-ink-muted">
			{m.sr06_attachments()} <span class="font-medium text-ink-faint">{m.sr06_optional()}</span>
		</span>
		<div class="flex flex-wrap items-center gap-2.5">
			{#each files as f, i (i)}
				<span
					class="inline-flex items-center gap-2 rounded-lg border border-line bg-white px-2.5 py-1.5 text-[12.5px]"
				>
					<Eye class="size-[15px] text-brand-blue" aria-hidden="true" />
					<b class="font-semibold">{f.name}</b>
					<span class="text-ink-faint">{formatBytes(f.size)}</span>
					<button
						type="button"
						class="rounded hover:bg-line-soft"
						aria-label={m.sr06_file_remove({ name: f.name })}
						onclick={() => (files = files.filter((_, j) => j !== i))}
					>
						<X class="size-3.5" aria-hidden="true" />
					</button>
				</span>
			{/each}
			<button
				type="button"
				class="inline-flex h-[30px] items-center gap-1.5 rounded-full border border-line-kbd bg-white px-2.5 text-[12.5px] font-semibold text-ink hover:bg-line-soft"
				onclick={() => fileInput?.click()}
			>
				<Plus class="size-3" aria-hidden="true" />{m.sr06_file()}
			</button>
			<input bind:this={fileInput} type="file" class="hidden" multiple onchange={pick} />
		</div>
		<label class="flex items-center gap-2 text-[13px]">
			<input type="checkbox" class="size-4 accent-brand-blue" bind:checked={withContext} />
			{m.sr06_context()}
		</label>
	</div>

	{#if failure}<Notice kind="error">{failure}</Notice>{/if}
	<div class="flex gap-2.5">
		<button
			type="submit"
			class="btn btn-primary"
			disabled={busy || !subject.trim() || !text.trim()}
		>
			{m.sr06_send()}
		</button>
		<button type="button" class="btn btn-neutral" onclick={reset}>{m.common_cancel()}</button>
	</div>
</form>
