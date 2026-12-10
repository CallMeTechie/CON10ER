<script lang="ts">
	import { X } from '@lucide/svelte';
	import Notice from './Notice.svelte';
	import Spinner from './Spinner.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import {
		schemaLabel,
		type BackupDatabaseRestore,
		type BackupRepository,
		type BackupSnapshot
	} from '#lib/backups.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';

	let {
		repository,
		snapshot,
		onclose
	}: {
		repository: BackupRepository;
		snapshot: BackupSnapshot;
		onclose: () => void;
	} = $props();

	type Kind = 'container' | 'binary' | 'systemd';
	let info = $state<BackupDatabaseRestore | undefined>();
	let failure = $state('');
	let variant = $state<Kind>('container');

	$effect(() => {
		const repoId = repository.id;
		const snapId = snapshot.id;
		info = undefined;
		failure = '';
		call(
			api.GET('/backup-repositories/{repositoryId}/snapshots/{snapshotId}/database-restore', {
				params: { path: { repositoryId: repoId, snapshotId: snapId } }
			})
		)
			.then((res) => {
				if (snapId !== snapshot.id) return;
				info = res;
				variant = res.detected;
			})
			.catch((err) => (failure = errorMessage(err)));
	});

	const current = $derived(info?.variants.find((v) => v.type === variant));
	const kindLabels: Record<Kind, () => string> = {
		container: m.bkp2_variant_container,
		binary: m.bkp2_variant_binary,
		systemd: m.bkp2_variant_systemd
	};

	/** The code block, split around the snapshot ID so it can be highlighted. */
	const codeParts = $derived.by(() => {
		const text = current?.restoreCommand ?? '';
		const id = info?.shortId ?? '';
		if (!id) return [text];
		return text.split(id).flatMap((part, i) => (i === 0 ? [part] : [id, part]));
	});

	async function copy() {
		if (!current) return;
		try {
			await navigator.clipboard.writeText(current.script);
			toasts.success(m.bkp2_restore_copied());
		} catch {
			toasts.error(m.copy_failed());
		}
	}

	function download() {
		if (!current || !info) return;
		const blob = new Blob([current.script], { type: 'text/x-shellscript' });
		const url = URL.createObjectURL(blob);
		const a = document.createElement('a');
		a.href = url;
		a.download = `con10er-restore-${info.shortId}-${current.type}.sh`;
		document.body.append(a);
		a.click();
		a.remove();
		URL.revokeObjectURL(url);
	}
</script>

<section
	aria-labelledby="bkp2-restore-title"
	class="flex flex-col gap-3 rounded-(--radius-card) border border-line-strong bg-card p-[18px]"
>
	<div class="flex items-center justify-between gap-3">
		<h2 id="bkp2-restore-title" class="font-display text-base font-bold">
			{m.bkp2_restore_title({ id: snapshot.shortId })}
		</h2>
		<button
			type="button"
			class="grid size-[30px] place-items-center rounded-md border border-line bg-card hover:bg-page"
			aria-label={m.bkp2_restore_close()}
			onclick={onclose}
		>
			<X class="size-3.5 text-ink-muted" aria-hidden="true" />
		</button>
	</div>
	{#if failure}
		<Notice kind="error">{failure}</Notice>
	{:else if !info || !current}
		<Spinner label={m.common_loading()} />
	{:else}
		<p class="text-[13px] leading-relaxed text-ink-muted">
			{m.bkp2_restore_intro()}
			{m.bkp2_restore_detected()}
			<b class="text-ink">{kindLabels[info.detected]()}</b>).
		</p>
		<ol class="list-decimal pl-5 text-[13px] leading-[1.7]">
			<li>{m.bkp2_restore_step_stop()} <code class="font-mono">{current.stopCommand}</code></li>
			<li>
				{info.driver === 'postgres' ? m.bkp2_restore_step_fetch_pg() : m.bkp2_restore_step_fetch()}
			</li>
			<li>{m.bkp2_restore_step_start({ schema: schemaLabel(info.currentSchemaVersion) })}</li>
			<li>{m.bkp2_restore_step_check()}</li>
		</ol>
		<pre
			class="overflow-x-auto rounded-[10px] bg-brand-anthracite px-3.5 py-3 font-mono text-xs leading-[1.7] text-[#e2e8f0]">{#each codeParts as part, i (i)}{#if i % 2 === 1}<span
						class="text-brand-mint">{part}</span
					>{:else}{part}{/if}{/each}</pre>
		<p class="text-xs text-ink-muted">
			{m.bkp2_restore_password_hint()}
			{#if info.needsSshAccess}{m.bkp2_restore_ssh_hint()}{/if}
		</p>
		<div class="flex flex-wrap items-center gap-2">
			<button
				type="button"
				class="h-8 rounded-lg border border-line-strong bg-card px-3 text-[13px] font-semibold text-brand-blue hover:bg-select"
				onclick={copy}
			>
				{m.bkp2_restore_copy()}
			</button>
			<button
				type="button"
				class="h-8 rounded-lg border border-line bg-card px-3 text-[13px] font-medium hover:bg-page"
				onclick={download}
			>
				{m.bkp2_restore_download()}
			</button>
			<span class="flex-1"></span>
			<span class="text-xs text-ink-muted" role="group" aria-label={m.bkp2_restore_variant()}>
				{m.bkp2_restore_variant()}:
				{#each info.variants as v, i (v.type)}
					{#if i > 0}<span aria-hidden="true">{' · '}</span>{/if}
					<button
						type="button"
						class="hover:text-ink {v.type === variant ? 'font-semibold text-ink' : ''}"
						aria-pressed={v.type === variant}
						onclick={() => (variant = v.type)}
					>
						{kindLabels[v.type]()}
					</button>
				{/each}
			</span>
		</div>
	{/if}
</section>
