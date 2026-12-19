<script lang="ts">
	/** Pods with status, restarts, node, age and links to logs and terminal. */
	import { FileText, SquareTerminal } from '@lucide/svelte';
	import { age, podTone, POD_TONE_CLASS, type KubePod } from '#lib/kubernetes.ts';
	import '#lib/kubernetes.css';
	import { session } from '#lib/session.svelte.ts';
	import { m } from '#lib/i18n.ts';

	let {
		envId,
		pods,
		showNamespace = false
	}: { envId: string; pods: KubePod[]; showNamespace?: boolean } = $props();

	const canLogs = $derived(session.canEnv('container:logs', envId));
	const canExec = $derived(session.canEnv('container:exec', envId));

	function podHref(p: KubePod, tab: 'logs' | 'terminal'): string {
		return `/kubernetes/pods/${encodeURIComponent(envId)}/${encodeURIComponent(p.namespace)}/${encodeURIComponent(p.name)}?tab=${tab}`;
	}
</script>

<div class="overflow-x-auto">
	<table class="k8s-table w-full">
		<thead>
			<tr>
				<th scope="col" class="w-[33%]">{m.k8s_col_pod()}</th>
				<th scope="col" class="w-[24%]">{m.k8s_col_status()}</th>
				<th scope="col" class="w-[10%]">{m.k8s_col_restarts()}</th>
				<th scope="col" class="w-[14%]">{m.k8s_col_node()}</th>
				<th scope="col" class="w-[8%]">{m.k8s_col_age()}</th>
				<th scope="col" class="w-[11%] text-right">
					<span class="sr-only">{m.k8s_col_actions()}</span>
				</th>
			</tr>
		</thead>
		<tbody>
			{#each pods as p (p.namespace + '/' + p.name)}
				{@const tone = POD_TONE_CLASS[podTone(p.status)]}
				<tr>
					<th scope="row">
						<span class="flex flex-col gap-0.5">
							<span class="font-mono text-xs break-words">{p.name}</span>
							{#if showNamespace}<span class="text-xs text-ink-muted">{p.namespace}</span>{/if}
						</span>
					</th>
					<td>
						<span
							class="inline-flex items-center gap-1.5 rounded-full px-2.5 py-1 text-[11px] font-bold tracking-[.04em] whitespace-nowrap uppercase {tone.chip}"
						>
							<span class="size-1.5 rounded-full {tone.dot}" aria-hidden="true"></span>
							{p.status}
						</span>
					</td>
					<td>
						<b class="tabular-nums {p.restarts > 0 ? 'text-[#B91C1C]' : 'text-ink'}">
							{p.restarts}
						</b>
					</td>
					<td><span class="text-xs whitespace-nowrap">{p.node || '–'}</span></td>
					<td><span class="text-xs whitespace-nowrap text-ink-muted">{age(p.createdAt)}</span></td>
					<td class="text-right">
						<span class="inline-flex gap-1.5">
							{#if canLogs}
								<a
									href={podHref(p, 'logs')}
									class="inline-grid size-[30px] place-items-center rounded-md border border-line bg-card text-brand-blue hover:bg-page"
									aria-label={m.k8s_logs_of({ name: p.name })}
									title={m.k8s_logs()}
								>
									<FileText class="size-4" aria-hidden="true" />
								</a>
							{/if}
							{#if canExec && p.phase === 'Running'}
								<a
									href={podHref(p, 'terminal')}
									class="inline-grid size-[30px] place-items-center rounded-md border border-line bg-card text-brand-blue hover:bg-page"
									aria-label={m.k8s_terminal_of({ name: p.name })}
									title={m.k8s_terminal()}
								>
									<SquareTerminal class="size-4" aria-hidden="true" />
								</a>
							{/if}
						</span>
					</td>
				</tr>
			{:else}
				<tr><td colspan="6" class="text-center text-ink-muted">{m.k8s_no_pods()}</td></tr>
			{/each}
		</tbody>
	</table>
</div>
