<script lang="ts">
	import { formatBytes, m } from '#lib/i18n.ts';
	import type { components } from '#lib/api/schema.d.ts';

	// "Kontingent von …" (0.6.0): what the operator gave the provider and what its tree uses.
	let { overview }: { overview: components['schemas']['ProviderOverview'] } = $props();

	const tiles = $derived([
		{
			label: m.vb06_s_sub_tenants(),
			used: overview.usage.tenants,
			max: overview.quota.tenants,
			text: (n: number) => String(n)
		},
		{
			label: m.ten_hosts(),
			used: overview.usage.hosts,
			max: overview.quota.hosts,
			text: (n: number) => String(n)
		},
		{
			label: m.ten_storage(),
			used: overview.usage.storageBytes,
			max: overview.quota.storageBytes,
			text: (n: number) => formatBytes(n)
		}
	]);
	const pct = (used: number, max: number) =>
		max > 0 ? Math.min(100, Math.round((used / max) * 100)) : 0;
</script>

<section class="card flex flex-col gap-3 px-5 py-[18px]" aria-labelledby="prov-quota">
	<h2 id="prov-quota" class="font-display text-base font-bold">
		{m.vb06_quota_of({ name: overview.provider.name })}
	</h2>
	<p class="text-[13px] text-ink-muted">{m.vb06_quota_text()}</p>
	<div class="grid gap-3 md:grid-cols-3">
		{#each tiles as tile (tile.label)}
			<div class="flex flex-col gap-1.5 rounded-[10px] border border-line px-3.5 py-3">
				<span class="text-[12.5px] text-ink-muted">{tile.label}</span>
				<span class="font-display text-lg font-bold">
					{tile.max > 0
						? m.vb06_of({ used: tile.text(tile.used), max: tile.text(tile.max) })
						: m.vb06_of_unlimited({ used: tile.text(tile.used) })}
				</span>
				<progress class="pbar" max="100" value={pct(tile.used, tile.max)} aria-label={tile.label}
				></progress>
			</div>
		{/each}
	</div>
</section>

<style>
	.pbar {
		appearance: none;
		width: 100%;
		height: 6px;
		border: 0;
		border-radius: 999px;
		overflow: hidden;
		background: #eef1f6;
	}
	.pbar::-webkit-progress-bar {
		background: #eef1f6;
		border-radius: 999px;
	}
	.pbar::-webkit-progress-value {
		background: var(--color-lv-provider);
		border-radius: 999px;
	}
	.pbar::-moz-progress-bar {
		background: var(--color-lv-provider);
		border-radius: 999px;
	}
</style>
