<script lang="ts">
	import {
		Container,
		Layers,
		Server,
		CircleCheck,
		CircleAlert,
		LoaderCircle
	} from '@lucide/svelte';
	import { api, type Health, type SystemInfo } from '#lib';
	import StatCard from '#lib/components/StatCard.svelte';

	let info = $state<SystemInfo | undefined>();
	let health = $state<Health | undefined>();
	let failed = $state(false);

	async function load() {
		try {
			const [i, h] = await Promise.all([api.GET('/system/info'), api.GET('/system/health')]);
			info = i.data;
			health = h.data ?? (h.error as Health | undefined);
			failed = !i.data;
		} catch {
			failed = true;
		}
	}

	$effect(() => {
		load();
		const t = setInterval(load, 15_000);
		return () => clearInterval(t);
	});

	const fmt = new Intl.DateTimeFormat('de-DE', { dateStyle: 'medium', timeStyle: 'short' });
</script>

<svelte:head><title>Dashboard · CON10ER</title></svelte:head>

<div class="mx-auto flex max-w-6xl flex-col gap-8">
	<header>
		<h1 class="font-display text-3xl font-bold">Dashboard</h1>
		<p class="mt-1 text-ink-muted">Alle Container, Stacks und Hosts auf einen Blick.</p>
	</header>

	<section class="grid gap-4 sm:grid-cols-3" aria-label="Kennzahlen">
		<StatCard label="Container" value="–" icon={Container} hint="ab Meilenstein M1" />
		<StatCard label="Stacks" value="–" icon={Layers} hint="ab Meilenstein M3" />
		<StatCard label="Hosts" value="–" icon={Server} hint="ab Meilenstein M2" />
	</section>

	<section
		class="rounded-(--radius-card) border border-line bg-surface-raised p-6"
		aria-labelledby="srv"
	>
		<h2 id="srv" class="font-display text-lg font-semibold">Server</h2>

		{#if failed}
			<p class="mt-4 flex items-center gap-2 text-status-danger">
				<CircleAlert class="size-5" aria-hidden="true" /> Der Server ist nicht erreichbar.
			</p>
		{:else if !info}
			<p class="mt-4 flex items-center gap-2 text-ink-muted">
				<LoaderCircle class="size-5 animate-spin" aria-hidden="true" /> Lade Status …
			</p>
		{:else}
			<dl class="mt-4 grid gap-x-8 gap-y-3 text-sm sm:grid-cols-2">
				<div class="flex justify-between gap-4 border-b border-line pb-2">
					<dt class="text-ink-muted">Version</dt>
					<dd class="font-mono">{info.version}</dd>
				</div>
				<div class="flex justify-between gap-4 border-b border-line pb-2">
					<dt class="text-ink-muted">Commit</dt>
					<dd class="font-mono">{info.commit.slice(0, 12)}</dd>
				</div>
				<div class="flex justify-between gap-4 border-b border-line pb-2">
					<dt class="text-ink-muted">Datenbank</dt>
					<dd>{info.database === 'sqlite' ? 'SQLite' : 'PostgreSQL'}</dd>
				</div>
				<div class="flex justify-between gap-4 border-b border-line pb-2">
					<dt class="text-ink-muted">Gestartet</dt>
					<dd>{fmt.format(new Date(info.startedAt))}</dd>
				</div>
			</dl>

			{#if health}
				<ul class="mt-5 flex flex-wrap gap-3">
					{#each health.checks as check (check.name)}
						<li
							class="flex items-center gap-2 rounded-full border px-3 py-1 text-sm
								{check.status === 'ok'
								? 'border-brand-mint/40 text-brand-mint'
								: 'border-status-danger/40 text-status-danger'}"
						>
							{#if check.status === 'ok'}
								<CircleCheck class="size-4" aria-hidden="true" />
							{:else}
								<CircleAlert class="size-4" aria-hidden="true" />
							{/if}
							{check.name === 'database' ? 'Datenbank' : check.name}
							{check.status === 'ok' ? 'bereit' : (check.message ?? 'Fehler')}
						</li>
					{/each}
				</ul>
			{/if}
		{/if}
	</section>
</div>
