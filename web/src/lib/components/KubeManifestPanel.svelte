<script lang="ts">
	/**
	 * "Manifest anwenden": paste or load YAML, server-side dry run with a diff against the
	 * live objects, then server-side apply (field manager con10er), optionally waiting for the
	 * rollout.
	 */
	import { Check, CircleX, TriangleAlert } from '@lucide/svelte';
	import { untrack } from 'svelte';
	import Spinner from './Spinner.svelte';
	import '#lib/runtime-pages.css';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { compactKubeDiff } from '#lib/kube-diff.ts';
	import type { KubeManifestResult, KubeObjectChange } from '#lib/kubernetes.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';

	let {
		envId,
		envName,
		namespace,
		canApply,
		initialManifest = '',
		onapplied
	}: {
		envId: string;
		envName: string;
		/** Namespace for objects without metadata.namespace ("" = none). */
		namespace: string;
		canApply: boolean;
		/** Manifest to start with (e.g. the fix of a finding of the Kubernetes check). */
		initialManifest?: string;
		onapplied?: () => void;
	} = $props();

	const uid = $props.id();
	let manifest = $state(untrack(() => initialManifest));
	let view = $state<'manifest' | 'diff'>('manifest');
	let preview = $state<KubeManifestResult | undefined>();
	let applied = $state<KubeManifestResult | undefined>();
	let busy = $state<'' | 'preview' | 'apply'>('');
	let failure = $state('');
	let wait = $state(true);
	let fileInput: HTMLInputElement | undefined = $state();
	let editor: HTMLTextAreaElement | undefined = $state();

	// A changed manifest or namespace makes the dry run stale.
	$effect(() => {
		void [manifest, namespace, envId];
		untrack(() => {
			preview = undefined;
			applied = undefined;
			failure = '';
			view = 'manifest';
		});
	});

	const changed = $derived((preview?.objects ?? []).filter((o) => o.action !== 'unchanged'));

	export function focus() {
		view = 'manifest';
		editor?.focus();
	}

	async function runPreview() {
		busy = 'preview';
		failure = '';
		try {
			const r = await call(
				api.POST('/environments/{envId}/kubernetes/manifest-previews', {
					params: { path: { envId } },
					body: { manifest, ...(namespace ? { namespace } : {}) }
				})
			);
			preview = r;
			if (r.ok) view = 'diff';
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = '';
		}
	}

	async function apply() {
		busy = 'apply';
		failure = '';
		try {
			const r = await call(
				api.POST('/environments/{envId}/kubernetes/manifest-applies', {
					params: { path: { envId } },
					body: { manifest, wait, ...(namespace ? { namespace } : {}) }
				})
			);
			applied = r;
			if (r.ok) {
				toasts.success(m.k8s_apply_done({ count: r.objects.length }));
				onapplied?.();
			}
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = '';
		}
	}

	async function loadFile(e: Event) {
		const f = (e.currentTarget as HTMLInputElement).files?.[0];
		if (!f) return;
		if (f.size > 1 << 20) {
			failure = m.k8s_manifest_too_large();
			return;
		}
		manifest = await f.text();
		(e.currentTarget as HTMLInputElement).value = '';
	}

	function actionLabel(o: KubeObjectChange): string {
		return o.action === 'new'
			? m.k8s_action_new()
			: o.action === 'changed'
				? m.k8s_action_changed()
				: m.k8s_action_unchanged();
	}

	function actionClass(o: KubeObjectChange): string {
		return o.action === 'new'
			? 'text-[#0F766E]'
			: o.action === 'changed'
				? 'text-[#92400E]'
				: 'text-ink-muted';
	}

	/** Diff lines of one object: changes with one line of context; new objects in full. */
	function rolloutText(o: KubeObjectChange): string {
		if (!o.rollout) return '';
		if (o.rollout === 'ok') return m.k8s_rollout_ok();
		if (o.rollout.startsWith('timeout'))
			return m.k8s_rollout_timeout({ detail: o.rollout.slice(9) });
		return o.rollout;
	}
</script>

<section
	aria-labelledby="{uid}-title"
	class="flex min-w-0 flex-col rounded-xl border border-[#C9D4E8] bg-card"
>
	<div class="design-lh flex flex-col gap-1 border-b border-line px-4 py-3.5">
		<h2 id="{uid}-title" class="font-display text-base font-bold">{m.k8s_manifest_title()}</h2>
		<span class="text-xs text-ink-muted">
			{namespace
				? m.k8s_manifest_sub_ns({ env: envName, namespace })
				: m.k8s_manifest_sub({ env: envName })}
		</span>
	</div>
	<div class="flex flex-col gap-3 px-4 py-3.5">
		<div class="design-lh flex gap-1.5" role="group" aria-label={m.k8s_manifest_view()}>
			{#each [['manifest', m.k8s_manifest_tab()], ['diff', m.k8s_diff_tab()]] as [v, label] (v)}
				<button
					type="button"
					aria-pressed={view === v}
					disabled={v === 'diff' && !preview?.ok}
					class="h-[30px] rounded-md border px-2.5 text-xs disabled:opacity-50 {view === v
						? 'border-brand-blue bg-[#EAF1FC] font-semibold text-brand-blue'
						: 'border-line bg-card font-medium text-ink'}"
					onclick={() => (view = v as 'manifest' | 'diff')}
				>
					{label}
				</button>
			{/each}
		</div>

		{#if view === 'manifest'}
			<label for="{uid}-yaml" class="sr-only">{m.k8s_manifest_label()}</label>
			<textarea
				id="{uid}-yaml"
				bind:this={editor}
				bind:value={manifest}
				rows="14"
				spellcheck="false"
				placeholder={m.k8s_manifest_placeholder()}
				class="input manifest resize-y py-2 font-mono text-[11.5px] leading-[1.6]"></textarea>
		{:else if preview}
			<ul class="flex flex-col gap-1.5 text-xs">
				{#each preview.objects as o (o.kind + o.namespace + o.name)}
					<li class="flex justify-between gap-3">
						<span class="min-w-0 truncate"><b>{o.kind}</b> {o.name}</span>
						<span class="font-semibold {actionClass(o)}">{actionLabel(o)}</span>
					</li>
				{/each}
			</ul>
			{#if changed.length}
				<div
					class="max-h-[340px] overflow-auto rounded-lg border border-line py-1.5 font-mono text-[11.5px] leading-[1.75]"
				>
					{#each changed as o, i (o.kind + o.namespace + o.name)}
						{#if i > 0}
							<div class="px-3 whitespace-pre text-[#5B6478] {i > 0 ? 'mt-1' : ''}">
								{`---  ${o.kind} ${o.name}${o.action === 'new' ? ` (${m.k8s_action_new()})` : ''}`}
							</div>
						{/if}
						{#each compactKubeDiff(o.before ?? '', o.after ?? '') as l, j (j)}
							{@const pad = '  '.repeat(l.depth)}
							{#if l.kind === 'add'}
								<div class="bg-[#E6FAF6] px-3 whitespace-pre text-[#0F766E]" title={l.full}>
									{`+ ${pad}${l.text}`}
								</div>
							{:else if l.kind === 'del'}
								<div class="bg-[#FDECEC] px-3 whitespace-pre text-[#B91C1C]" title={l.full}>
									{`- ${pad}${l.text}`}
								</div>
							{:else}
								<div class="px-3 whitespace-pre text-[#5B6478]">{`  ${pad}${l.text}`}</div>
							{/if}
						{/each}
					{/each}
				</div>
			{/if}
		{/if}

		{#if busy === 'preview'}
			<Spinner label={m.k8s_dry_running()} />
		{:else if busy === 'apply'}
			<Spinner label={wait ? m.k8s_applying_wait() : m.k8s_applying()} />
		{:else if failure}
			<div
				class="flex items-start gap-2.5 rounded-lg bg-[#FDECEC] px-3 py-2.5 text-xs font-semibold text-[#B91C1C]"
				role="alert"
			>
				<CircleX class="mt-px size-4 shrink-0" aria-hidden="true" />{failure}
			</div>
		{:else if applied}
			<div
				class="flex flex-col gap-1.5 rounded-lg px-3 py-2.5 text-xs {applied.ok
					? 'bg-[#E6FAF6] text-[#0F766E]'
					: 'bg-[#FDECEC] text-[#B91C1C]'}"
				role="status"
			>
				<b>
					{applied.ok ? m.k8s_apply_ok() : m.k8s_apply_failed({ message: applied.message ?? '' })}
				</b>
				{#each applied.objects.filter((o) => o.rollout) as o (o.kind + o.name)}
					<span>{o.kind} {o.name}: {rolloutText(o)}</span>
				{/each}
			</div>
		{:else if preview && !preview.ok}
			<div
				class="flex items-start gap-2.5 rounded-lg bg-[#FDECEC] px-3 py-2.5 text-xs font-semibold text-[#B91C1C]"
				role="alert"
			>
				<CircleX class="mt-px size-4 shrink-0" aria-hidden="true" />
				{m.k8s_dry_failed({ message: preview.message ?? '' })}
			</div>
		{:else if preview?.ok}
			<div
				class="flex items-center gap-2.5 rounded-lg bg-[#E6FAF6] px-3 py-2.5 text-xs font-semibold text-[#0F766E]"
				role="status"
			>
				<Check class="size-4 shrink-0" aria-hidden="true" />
				{changed.length ? m.k8s_dry_ok() : m.k8s_dry_nothing()}
			</div>
		{/if}
		{#if !canApply}
			<p class="flex items-start gap-2 text-xs text-ink-muted">
				<TriangleAlert class="mt-px size-3.5 shrink-0" aria-hidden="true" />{m.k8s_apply_no_right()}
			</p>
		{/if}

		<label class="flex items-center gap-2.5 text-[13px]">
			<input type="checkbox" bind:checked={wait} class="accent-brand-blue" />
			{m.k8s_wait_rollout()}
		</label>
		<div class="flex justify-end gap-2">
			<input
				type="file"
				accept=".yaml,.yml,.json,application/yaml,text/yaml"
				class="hidden"
				bind:this={fileInput}
				onchange={loadFile}
			/>
			<button
				type="button"
				class="btn h-9 border border-line bg-card px-3.5 text-[13px] font-medium text-ink hover:bg-page"
				onclick={() => fileInput?.click()}
			>
				{m.k8s_load_file()}
			</button>
			{#if preview?.ok && changed.length}
				<button
					type="button"
					class="btn btn-primary h-9"
					disabled={!canApply || !!busy || !!applied?.ok}
					onclick={apply}
				>
					{changed.length === 1 ? m.k8s_apply_one() : m.k8s_apply_count({ count: changed.length })}
				</button>
			{:else}
				<button
					type="button"
					class="btn btn-primary h-9"
					disabled={!canApply || !!busy || !manifest.trim()}
					onclick={runPreview}
				>
					{m.k8s_dry_run()}
				</button>
			{/if}
		</div>
	</div>
</section>

<style>
	/* .input fixes the height of single-line fields. */
	textarea.manifest {
		height: auto;
	}
</style>
