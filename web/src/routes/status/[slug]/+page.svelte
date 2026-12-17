<script lang="ts">
	import { page } from '$app/state';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { getLocale, m } from '#lib/i18n.ts';
	import { formatAvailability, formatDuration, type PublicStatusPage } from '#lib/monitoring.ts';
	import { usePolling } from '#lib/polling.svelte.ts';
	import { tenantInitials } from '#lib/tenants.ts';

	// Public status page (M32): no login, read only, no internal details. The server only
	// returns labels, availability per day and incidents with generated texts.
	const slug = $derived(page.params.slug ?? '');
	const preview = page.url.searchParams.get('preview') === '1';

	let data = $state<PublicStatusPage | undefined>();
	let failure = $state('');
	let loadedAt = $state(0);
	let now = $state(Date.now());

	async function load() {
		try {
			data = await call(api.GET('/public/status/{slug}', { params: { path: { slug } } }));
			loadedAt = Date.now();
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}
	usePolling(load, 60_000);
	$effect(() => {
		const t = setInterval(() => (now = Date.now()), 5_000);
		return () => clearInterval(t);
	});

	const tag = () => (getLocale() === 'en' ? 'en-GB' : 'de-DE');
	const tz = $derived(
		new Intl.DateTimeFormat(tag(), { timeZoneName: 'short' })
			.formatToParts(new Date())
			.find((p) => p.type === 'timeZoneName')?.value ?? ''
	);

	const statusText = {
		operational: m.sp_operational,
		degraded: m.sp_degraded,
		outage: m.sp_outage,
		unknown: m.sp_unknown
	};
	const statusTone = {
		operational: 'text-success-ink',
		degraded: 'text-warning-ink',
		outage: 'text-danger-ink',
		unknown: 'text-ink-muted'
	};
	const dotTone = {
		operational: 'bg-dot-ok',
		degraded: 'bg-status-warning',
		outage: 'bg-status-danger',
		unknown: 'bg-dot-neutral'
	};
	const dayTone = {
		ok: 'bg-dot-ok',
		degraded: 'bg-status-warning',
		outage: 'bg-status-danger',
		none: 'bg-line'
	};

	const banner = $derived.by(() => {
		if (!data) return undefined;
		const affected = data.services.filter((s) => s.status === 'degraded' || s.status === 'outage');
		switch (data.status) {
			case 'outage':
				return {
					box: 'border-[#f5c2c2] bg-[#fdecec]',
					title: 'text-danger-ink',
					dot: 'bg-status-danger',
					head: m.sp_head_outage(),
					text: m.sp_text_affected({ names: affected.map((s) => s.label).join(', ') })
				};
			case 'degraded':
				return {
					box: 'border-[#f6d79b] bg-[#fff6e5]',
					title: 'text-warning-ink',
					dot: 'bg-status-warning',
					head: m.sp_head_degraded(),
					text: m.sp_text_affected({ names: affected.map((s) => s.label).join(', ') })
				};
			default:
				return {
					box: 'border-[#a7e9dc] bg-chip-ok',
					title: 'text-success-ink',
					dot: 'bg-dot-ok',
					head: m.sp_head_ok(),
					text: m.sp_text_ok()
				};
		}
	});

	function when(i: PublicStatusPage['incidents'][number]): string {
		const start = new Date(i.startedAt);
		const today = new Date().toDateString() === start.toDateString();
		const time = new Intl.DateTimeFormat(tag(), { hour: '2-digit', minute: '2-digit' });
		const date = new Intl.DateTimeFormat(tag(), {
			day: '2-digit',
			month: '2-digit',
			year: 'numeric'
		});
		const head = today
			? m.sp_today({ time: time.format(start) })
			: `${date.format(start)}, ${time.format(start)}`;
		if (!i.endedAt) return head;
		const end = new Date(i.endedAt);
		return start.toDateString() === end.toDateString() ? `${head}–${time.format(end)}` : head;
	}

	type Incident = PublicStatusPage['incidents'][number];
	function incTitle(i: Incident): string {
		const name = i.service;
		return i.kind === 'down'
			? m.sp_inc_down({ name })
			: i.kind === 'slow'
				? m.sp_inc_slow({ name })
				: m.sp_inc_partial({ name });
	}
	function incText(i: Incident): string {
		if (!i.endedAt) {
			const dur = formatDuration((now - new Date(i.startedAt).getTime()) / 1000);
			return i.kind === 'down'
				? m.sp_inc_down_now({ dur })
				: i.kind === 'slow'
					? m.sp_inc_slow_now({ dur })
					: m.sp_inc_partial_now({ dur });
		}
		const dur = formatDuration(
			(new Date(i.endedAt).getTime() - new Date(i.startedAt).getTime()) / 1000
		);
		return i.kind === 'down'
			? m.sp_inc_down_done({ dur })
			: i.kind === 'slow'
				? m.sp_inc_slow_done({ dur })
				: m.sp_inc_partial_done({ dur });
	}

	const host = typeof location === 'undefined' ? '' : location.host;
	const ago = $derived(Math.max(0, Math.round((now - loadedAt) / 1000)));
</script>

<svelte:head>
	<title>{data ? `${data.title} · ${m.sp_status()}` : m.sp_status()}</title>
</svelte:head>

<div class="min-h-screen bg-page text-ink">
	{#if preview}
		<div class="bg-[#0e7490] px-4 py-2 text-center text-[13px] text-white">
			{m.sp_preview_banner({ address: `${host}/status/${slug}` })}
		</div>
	{/if}
	<main class="mx-auto flex max-w-[820px] flex-col gap-7 px-4 pt-10 pb-12">
		{#if failure && !data}
			<div class="card p-8 text-center">
				<h1 class="font-display text-xl font-bold">{m.sp_not_found()}</h1>
				<p class="mt-2 text-sm text-ink-muted">{m.sp_not_found_text()}</p>
			</div>
		{:else if data && banner}
			<header class="flex flex-wrap items-center justify-between gap-4">
				<div class="flex items-center gap-3">
					<span
						class="grid size-11 place-items-center rounded-[10px] bg-[#0e7490] font-display text-lg font-bold text-white"
						aria-hidden="true"
					>
						{tenantInitials(data.title)}
					</span>
					<div>
						<h1 class="font-display text-xl leading-tight font-bold">{data.title}</h1>
						{#if data.description}<p class="text-[13px] text-ink-muted">{data.description}</p>{/if}
					</div>
				</div>
				<a
					href="/status/{encodeURIComponent(slug)}/feed.atom"
					class="inline-flex h-[38px] items-center rounded-lg border border-[#0e7490] bg-white px-3.5 text-[13px] font-semibold text-[#0e7490] hover:bg-chip-info"
				>
					{m.sp_subscribe()}
				</a>
			</header>

			<section
				class="flex items-start gap-3 rounded-xl border px-5 py-4 {banner.box}"
				aria-live="polite"
			>
				<span class="mt-1.5 size-2.5 shrink-0 rounded-full {banner.dot}" aria-hidden="true"></span>
				<div>
					<h2 class="text-base font-bold {banner.title}">{banner.head}</h2>
					<p class="text-[13px] {banner.title}">{banner.text}</p>
				</div>
			</section>

			<section class="card flex flex-col px-[22px] py-1.5" aria-label={m.sp_services()}>
				{#each data.services as s, i (i)}
					<div class="flex flex-col gap-2.5 py-4 {i ? 'border-t border-line-soft' : ''}">
						<div class="flex items-start justify-between gap-3">
							<div>
								<h3 class="text-[15px] font-bold">{s.label}</h3>
								{#if s.description}<p class="text-[13px] text-ink-muted">{s.description}</p>{/if}
							</div>
							<span
								class="inline-flex items-center gap-1.5 text-xs font-semibold {statusTone[
									s.status
								]}"
							>
								<span class="size-[7px] rounded-full {dotTone[s.status]}" aria-hidden="true"
								></span>{statusText[s.status]()}
							</span>
						</div>
						<div
							class="flex h-[30px] gap-[3px]"
							role="img"
							aria-label={m.sp_bars_label({ value: formatAvailability(s.availability90d) })}
						>
							{#each s.days as d (d.day)}
								<span class="h-full min-w-0 flex-1 rounded-[2px] {dayTone[d.status]}" title={d.day}
								></span>
							{/each}
						</div>
						<div class="flex justify-between text-xs text-ink-muted">
							<span>{m.sp_90_days_ago()}</span>
							<span>
								{s.availability90d != null
									? m.sp_available({ value: formatAvailability(s.availability90d) })
									: '–'}
							</span>
							<span>{m.sp_today_short()}</span>
						</div>
					</div>
				{:else}
					<p class="py-4 text-sm text-ink-muted">{m.sp_no_services()}</p>
				{/each}
			</section>

			<section class="flex flex-col">
				<h2 class="border-b border-line pb-2 font-display text-lg font-bold">{m.sp_incidents()}</h2>
				{#each data.incidents as i (i.startedAt + i.title)}
					<div class="flex flex-col gap-0.5 border-b border-line py-3.5">
						<span class="text-xs text-ink-muted">{when(i)}</span>
						<b class="text-sm">{incTitle(i)}</b>
						<span class="text-sm">{incText(i)}</span>
					</div>
				{:else}
					<p class="py-3.5 text-sm text-ink-muted">{m.sp_no_incidents()}</p>
				{/each}
			</section>

			<footer
				class="flex flex-wrap justify-between gap-2 border-t border-line pt-4 text-xs text-ink-muted"
			>
				<span>{m.sp_footer({ tz, ago: String(ago) })}</span>
				<span>{m.sp_powered()}</span>
			</footer>
		{:else}
			<p class="text-sm text-ink-muted">{m.common_loading()}</p>
		{/if}
	</main>
</div>
