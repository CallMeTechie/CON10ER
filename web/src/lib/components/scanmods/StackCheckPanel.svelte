<script lang="ts">
	import { RefreshCw, Sparkles } from '@lucide/svelte';
	import Notice from '#lib/components/Notice.svelte';
	import Spinner from '#lib/components/Spinner.svelte';
	import {
		api,
		call,
		errorMessage,
		type Environment,
		type ModuleFinding,
		type ModuleFindingPage
	} from '#lib/api/client.ts';
	import { assistantDock } from '#lib/assistantdock.svelte.ts';
	import { effectLabel, moduleName, vulnTabHref } from '#lib/scanmods.ts';
	import { formatRelative, m } from '#lib/i18n.ts';
	import ModuleIcon from './ModuleIcon.svelte';
	import ModuleScanDialog from './ModuleScanDialog.svelte';
	import SevBadge from './SevBadge.svelte';

	/** "Prüfung" of a stack (0.9.0): configuration check and secret scan of this stack. */
	let {
		stackId,
		stackName,
		environmentId,
		modules,
		oncount
	}: {
		stackId: string;
		stackName: string;
		environmentId: string;
		/** Usable modules of the tenant (config, secrets). */
		modules: string[];
		oncount?: (n: number) => void;
	} = $props();

	let pages = $state<Record<string, ModuleFindingPage>>({});
	let failure = $state('');
	let envs = $state<Environment[]>([]);
	let scanModule = $state('config');
	let scanOpen = $state(false);

	async function load() {
		try {
			const out: Record<string, ModuleFindingPage> = {};
			for (const mod of ['config', 'secrets'] as const) {
				out[mod] = await call(
					api.GET('/scan-modules/{module}/findings', {
						params: {
							path: { module: mod },
							query: { stackId, environmentId, status: 'all', limit: 200 }
						}
					})
				);
			}
			pages = out;
			failure = '';
			oncount?.(open('config').length + open('secrets').length);
		} catch (err) {
			failure = errorMessage(err);
		}
	}
	$effect(() => {
		void stackId;
		void load();
	});

	function open(mod: string): ModuleFinding[] {
		return (pages[mod]?.items ?? []).filter(
			(f) => mod !== 'config' || f.action !== 'show' || f.excepted
		);
	}

	// One row per rule, services together.
	function rows(mod: string) {
		const out: { f: ModuleFinding; services: string[] }[] = [];
		for (const f of open(mod)) {
			const r = out.find((x) => x.f.ruleId === f.ruleId && x.f.title === f.title);
			if (r) {
				if (f.service && !r.services.includes(f.service)) r.services.push(f.service);
			} else out.push({ f, services: f.service ? [f.service] : [] });
		}
		return out;
	}

	function effectText(f: ModuleFinding): string {
		if (f.excepted) return f.falsePositive ? m.sm_false_alarm() : m.sm_exception_short();
		return effectLabel(f.action);
	}

	function askFix() {
		assistantDock.ask(m.sm_ask_stack_fix({ stack: stackName }));
	}

	async function openScan(mod: string) {
		scanModule = mod;
		if (!envs.length) envs = await call(api.GET('/environments')).catch(() => []);
		scanOpen = true;
	}
</script>

<div class="flex flex-col gap-3">
	{#if failure}<Notice kind="error">{failure}</Notice>{/if}
	{#each ['config', 'secrets'] as mod (mod)}
		{@const p = pages[mod]}
		{@const run = p?.runs[0]}
		{#if modules.includes(mod) || run}
			<section class="card overflow-hidden">
				<div
					class="flex items-center justify-between gap-3 border-b border-line-soft px-3.5 py-2.5"
				>
					<span class="flex items-center gap-2">
						<ModuleIcon module={mod} size={24} /><b class="text-[13px]">{moduleName(mod)}</b>
					</span>
					<span class="flex items-center gap-2 text-xs whitespace-nowrap text-ink-muted">
						{#if run}
							{run.source === 'assistant' ? m.sm_check_by_assistant() : m.sm_check_last()} · {formatRelative(
								run.startedAt
							)}
						{/if}
						{#if modules.includes(mod)}
							<button type="button" class="btn btn-ghost btn-sm" onclick={() => openScan(mod)}>
								<RefreshCw class="size-3.5" aria-hidden="true" />{m.sm_btn_check_now()}
							</button>
						{/if}
					</span>
				</div>
				{#if !p}
					<div class="p-4"><Spinner label={m.common_loading()} /></div>
				{:else if !run}
					<p class="px-4 py-5 text-sm text-ink-muted">{m.sm_no_runs()}</p>
				{:else}
					<table class="w-full text-[13px]">
						<caption class="sr-only">{moduleName(mod)}</caption>
						<tbody>
							{#each rows(mod) as r (r.f.runId + r.f.seq)}
								<tr class="border-b border-line-soft last:border-b-0">
									<td class="w-px py-2.5 pr-2 pl-3.5"><SevBadge sev={r.f.severity} /></td>
									<td class="py-2.5">
										<b>{r.f.title}</b>
										<div class="text-xs text-ink-faint">
											{r.services.join(', ') || r.f.location}{r.f.detail.masked
												? ' · ' + r.f.detail.masked
												: ''}
										</div>
									</td>
									<td class="py-2.5 pr-3.5 text-right text-xs text-ink-muted">{effectText(r.f)}</td>
								</tr>
							{:else}
								<tr><td class="px-4 py-5 text-sm text-ink-muted">{m.sm_empty_findings()}</td></tr>
							{/each}
						</tbody>
					</table>
				{/if}
			</section>
		{/if}
	{/each}
	<div class="flex flex-wrap items-center gap-2">
		<button type="button" class="btn btn-primary btn-sm" onclick={askFix}>
			<Sparkles class="size-3.5" aria-hidden="true" />{m.sm_btn_assistant_fix()}
		</button>
		<a class="btn btn-ghost btn-sm" href={vulnTabHref('config', { stack: stackId })}>
			{m.sm_check_all()}
		</a>
	</div>
</div>

<ModuleScanDialog
	bind:open={scanOpen}
	module={scanModule}
	environments={envs}
	preset={{ envId: environmentId, stackId }}
	onstarted={() => setTimeout(() => void load(), 4000)}
/>
