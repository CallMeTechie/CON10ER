<script lang="ts">
	import { MoreHorizontal, Plus } from '@lucide/svelte';
	import Menu from './Menu.svelte';
	import RuntimeBadge from './RuntimeBadge.svelte';
	import TenantBadge from './tenants/TenantBadge.svelte';
	import type { Environment } from '#lib/api/client.ts';
	import { hostMenuEntries } from '#lib/hostmenu.ts';
	import type { IngressHost } from '#lib/ingress.svelte.ts';
	import { ingressText, platformLine, platformStatus, TONE_CLASS } from '#lib/platforms.ts';
	import { m } from '#lib/i18n.ts';

	/**
	 * "Hosts und Eingang" (M31, mockup HostsPlatforms): runtime with its platform line, tenant,
	 * how the entrance reaches the host and whether that works.
	 */
	let {
		environments,
		ingressHosts,
		modeText,
		showTenants,
		canManage,
		onenroll,
		onrename,
		onscansettings,
		ondelete,
		onhostshell
	}: {
		environments: Environment[];
		ingressHosts: Record<string, IngressHost>;
		/** "Eingang: CON10ER Edge. …" below the title. */
		modeText: string;
		showTenants: boolean;
		canManage: boolean;
		onenroll: (env: Environment) => void;
		onrename: (env: Environment) => void;
		onscansettings: (env: Environment) => void;
		ondelete: (env: Environment) => void;
		onhostshell: (env: Environment, on: boolean) => void;
	} = $props();
</script>

<section class="overflow-hidden rounded-xl border border-line bg-card">
	<div
		class="flex flex-wrap items-center justify-between gap-3 border-b border-line px-[18px] py-3.5"
	>
		<div>
			<h2 class="font-display text-base font-bold">{m.plat_table_title()}</h2>
			<p class="mt-1 text-[13px] text-ink-muted">{modeText}</p>
		</div>
		{#if canManage}
			<a href="/hosts/new" class="btn btn-primary">
				<Plus class="size-4" aria-hidden="true" />{m.hosts_add()}
			</a>
		{/if}
	</div>
	<div class="overflow-x-auto">
		<table class="plat-table w-full">
			<thead>
				<tr>
					<th scope="col" class="w-[18%]">{m.plat_col_host()}</th>
					<th scope="col" class="w-[28%]">{m.plat_col_runtime()}</th>
					{#if showTenants}<th scope="col" class="w-[9%]">{m.plat_col_tenant()}</th>{/if}
					<th scope="col" class="w-[25%]">{m.edge_col_ingress()}</th>
					<th scope="col" class="w-[20%]">{m.rt_col_status()}</th>
					<th scope="col" class="w-[48px]"><span class="sr-only">{m.rt_col_actions()}</span></th>
				</tr>
			</thead>
			<tbody>
				{#each environments as env (env.id)}
					{@const ih = ingressHosts[env.id]}
					{@const st = platformStatus(env, ih)}
					{@const menu = hostMenuEntries(env, {
						canManage,
						onenroll: () => onenroll(env),
						onrename: () => onrename(env),
						onscansettings: () => onscansettings(env),
						ondelete: () => ondelete(env),
						onhostshell: (on) => onhostshell(env, on)
					})}
					<tr>
						<th scope="row">
							<span class="font-display text-sm font-bold break-all">{env.name}</span>
						</th>
						<td>
							<span class="flex flex-col items-start gap-[3px]">
								<RuntimeBadge {env} plain />
								<span class="text-xs text-ink-muted">{platformLine(env, ih)}</span>
							</span>
						</td>
						{#if showTenants}
							<td>
								{#if env.tenantId}
									<span title={env.tenantName}>
										<TenantBadge id={env.tenantId} name={env.tenantName ?? ''} size="sm" />
									</span>
									<span class="sr-only">{env.tenantName}</span>
								{/if}
							</td>
						{/if}
						<td>
							<span class="text-[12.5px]" title={ih?.message ?? undefined}>{ingressText(ih)}</span>
						</td>
						<td>
							<span
								class="inline-flex items-center gap-1.5 text-xs font-semibold whitespace-nowrap {TONE_CLASS[
									st.tone
								].text}"
								title={st.title}
							>
								<span class="size-[7px] shrink-0 rounded-full {TONE_CLASS[st.tone].dot}"></span>
								{st.text}
							</span>
						</td>
						<td class="text-right">
							{#if menu.length}
								<Menu
									label={m.hosts_actions_for({ name: env.name })}
									items={menu}
									triggerClass="inline-grid size-7 place-items-center rounded-lg hover:bg-page"
								>
									{#snippet trigger()}<MoreHorizontal
											class="size-4 text-ink-faint"
											aria-hidden="true"
										/>{/snippet}
								</Menu>
							{/if}
						</td>
					</tr>
				{/each}
			</tbody>
		</table>
	</div>
</section>

<style>
	.plat-table {
		border-collapse: separate;
		border-spacing: 0;
	}
	.plat-table thead th {
		font-size: 12px;
		font-weight: 600;
		color: var(--color-ink-muted);
		text-align: left;
		padding: 10px 14px;
		background: #f8fafc;
		border-bottom: 1px solid var(--color-line);
	}
	.plat-table tbody th,
	.plat-table td {
		text-align: left;
		font-weight: 400;
		padding: 12px 14px;
		border-bottom: 1px solid #eef1f6;
		vertical-align: middle;
	}
	.plat-table td {
		font-size: 13px;
	}
	.plat-table td.text-right {
		text-align: right;
	}
	.plat-table tbody tr:last-child td,
	.plat-table tbody tr:last-child th {
		border-bottom: 0;
	}
</style>
