<script lang="ts">
	import { Check, Info, Wrench, X } from '@lucide/svelte';
	import { page } from '$app/state';
	import Spinner from '../Spinner.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { m, roleLabel } from '#lib/i18n.ts';
	import {
		endView,
		pagePermissions,
		type ViewExplanation,
		type ViewSession
	} from '#lib/viewas.svelte.ts';
	type Perm = ViewExplanation['permissions'][number];
	type Env = ViewExplanation['environments'][number];

	// "Warum sieht sie das?" (0.6.0): a support tool of the green bar. It explains, from the
	// person's real roles, groups and host bindings, which permissions of the current page they
	// hold and which are missing. The person never sees it.
	let { view, open = $bindable(false) }: { view: ViewSession; open?: boolean } = $props();

	let data = $state<ViewExplanation | undefined>();
	let error = $state('');
	let loadedFor = '';

	$effect(() => {
		const path = page.url.pathname;
		if (!open || loadedFor === path) return;
		loadedFor = path;
		data = undefined;
		error = '';
		const perms = pagePermissions(path);
		call(api.GET('/view-sessions/current/explain', { params: { query: { perm: perms } } }))
			.then((d) => (data = d))
			.catch((err) => (error = errorMessage(err)));
	});
	$effect(() => {
		if (!open) loadedFor = '';
	});

	// Sources come as key=value pairs ("group=Sekretariat;role=viewer;host=kw-app-01").
	function source(src: string): string {
		return src
			.split(';')
			.map((part) => {
				const [k = '', v = ''] = part.split('=');
				const r = k === 'role' ? roleLabel(v) : v;
				return k === 'group'
					? m.vb06_src_group({ name: r })
					: k === 'host'
						? m.vb06_src_host({ name: r })
						: m.vb06_src_role({ name: r });
			})
			.join(' · ');
	}
	const first = $derived(view.targetName.split(' ')[0] ?? view.targetName);
	const missing = $derived(
		data?.permissions.filter((p: Perm) => !p.global && p.missing.length > 0) ?? []
	);
	const admin = $derived(data?.admins?.[0]);
</script>

{#if open}
	<aside
		class="fixed top-[52px] right-0 bottom-0 z-40 flex w-[380px] max-w-full flex-col border-l border-line bg-card shadow-[0_0_40px_rgba(16,24,40,.18)]"
		aria-label={m.vb06_tool_title()}
	>
		<div class="flex items-center gap-2.5 bg-lv-me px-[18px] py-3 text-white">
			<Wrench class="size-4 shrink-0" aria-hidden="true" />
			<div class="min-w-0 flex-1">
				<p class="text-sm font-semibold">{m.vb06_tool_title()}</p>
				<p class="text-xs opacity-90">{m.vb06_tool_sub({ name: first })}</p>
			</div>
			<button
				type="button"
				class="rounded p-1 hover:bg-white/15"
				aria-label={m.common_close()}
				onclick={() => (open = false)}
			>
				<X class="size-4" aria-hidden="true" />
			</button>
		</div>
		<div class="flex flex-1 flex-col gap-4 overflow-y-auto p-[18px] text-[13px]">
			<h2 class="text-sm font-semibold">{m.vb06_tool_why({ name: first })}</h2>
			{#if error}
				<p class="text-danger-ink">{error}</p>
			{:else if !data}
				<Spinner />
			{:else}
				<dl class="grid grid-cols-[120px_1fr] gap-x-3 gap-y-2">
					<dt class="text-ink-muted">{m.vb06_tool_role()}</dt>
					<dd>
						<span
							class="rounded-full bg-chip-neutral px-2 py-0.5 text-[11px] font-semibold tracking-wide uppercase"
						>
							{roleLabel(data.role)}
						</span>
					</dd>
					<dt class="text-ink-muted">{m.vb06_tool_group()}</dt>
					<dd>{data.groups.length ? data.groups.join(', ') : '–'}</dd>
					<dt class="text-ink-muted">{m.vb06_tool_envs()}</dt>
					<dd>
						{data.environments.length
							? m.vb06_tool_envs_value({
									names: data.environments.map((e: Env) => e.name).join(', '),
									count: data.environments.length
								})
							: '–'}
					</dd>
				</dl>
				<div class="flex flex-col gap-2">
					<h3 class="font-semibold">{m.vb06_tool_page()}</h3>
					{#each data.permissions as p (p.permission)}
						<div class="flex items-start gap-2">
							{#if p.global || p.environments.length > 0}
								<Check class="mt-0.5 size-4 shrink-0 text-success-ink" aria-hidden="true" />
							{:else}
								<X class="mt-0.5 size-4 shrink-0 text-danger-ink" aria-hidden="true" />
							{/if}
							<p>
								<code
									class="rounded border border-line bg-brand-light px-1.5 py-px font-mono text-xs"
								>
									{p.permission}
								</code>
								{#if p.global}
									{m.vb06_tool_everywhere()}
								{:else if p.environments.length > 0}
									{m.vb06_tool_on_hosts({
										names: p.environments.map((e: Env) => e.name).join(', ')
									})}
									{#if p.missing.length}· {m.vb06_tool_missing_on({
											names: p.missing.map((e: Env) => e.name).join(', ')
										})}{/if}
								{:else}
									{m.vb06_tool_missing()}
								{/if}
								{#if p.sources.length}
									<span class="block text-xs text-ink-muted">
										{m.vb06_tool_via({ sources: p.sources.map(source).join('; ') })}
									</span>
								{/if}
							</p>
						</div>
					{/each}
				</div>
				{#if missing.length}
					<div class="flex gap-2.5 rounded-[10px] border border-lv-me-line bg-lv-me-bg p-3">
						<Info class="mt-0.5 size-4 shrink-0 text-lv-me" aria-hidden="true" />
						<p>
							<b>{m.vb06_tool_solution()}</b>
							{m.vb06_tool_solution_text({
								perms: missing.map((p: Perm) => p.permission).join(', '),
								name: first,
								admin: admin ?? m.vb06_tool_an_admin()
							})}
						</p>
					</div>
				{:else}
					<p class="text-ink-muted">{m.vb06_tool_all_there({ name: first })}</p>
				{/if}
				<button
					type="button"
					class="btn btn-secondary self-start"
					onclick={() => void endView(`/settings/server/tenants/${view.tenantId}`)}
				>
					{m.vb06_tool_open_rights({ name: first })}
				</button>
			{/if}
		</div>
	</aside>
{/if}
