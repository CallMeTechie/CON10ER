<script lang="ts">
	import { ArrowRight, Check, Download, Eye, Headset, Info, Package } from '@lucide/svelte';
	import { meCloud } from '#lib/cloud.svelte.ts';
	import { formatBytes, m } from '#lib/i18n.ts';
	import {
		avatarClass,
		durationShort,
		eventText,
		initials,
		roleLine,
		when,
		type SupportRequest,
		type SupportRequestMessage
	} from '#lib/supportrequests.ts';

	/**
	 * The thread of a request (0.6.0) as the server returns it for the viewer: messages,
	 * internal notes of the viewer's level, answers of the vendor and events ("… hat die
	 * Anfrage weitergegeben"). The person who asked sees answers of the helpers in light blue.
	 */
	let {
		request: r,
		mode,
		onrelease
	}: {
		request: SupportRequest;
		mode: 'user' | 'admin';
		onrelease?: (msg: SupportRequestMessage) => void;
	} = $props();

	const base = $derived(`/api/v1/support/requests/${r.number}`);
	const operator = $derived(r.viewerLevels.includes('server'));
	const firstId = $derived(r.messages.find((x) => x.kind === 'message')?.id);
	const vendorNo = $derived(r.escalation?.vendorNumber);
	// When the provider also runs the server, its operator messages read as the provider's.
	const operatorIsProvider = $derived(
		!!r.providerName && !r.path.some((p) => p.level === 'server')
	);
	const shown = (msg: SupportRequestMessage): SupportRequestMessage =>
		msg.level === 'server' && operatorIsProvider ? { ...msg, level: 'provider' } : msg;

	function orgOf(level: SupportRequestMessage['level']): string {
		if (level === 'tenant') return r.tenantName;
		if (level === 'provider') return r.providerName ?? m.sr06_level_provider();
		return meCloud() ? m.cloud_sr06_operator() : m.sr06_operator();
	}
	function sub(msg: SupportRequestMessage): string {
		switch (msg.kind) {
			case 'note':
				return m.sr06_note_only({ org: orgOf(msg.level) });
			case 'vendor':
			case 'remote_request':
				return m.sr06_role_vendor();
			case 'to_vendor':
				return m.sr06_to_vendor_line();
		}
		const role = roleLine(shown(msg), r);
		if (msg.event === 'forwarded') {
			const target =
				msg.targetLevel === 'server'
					? meCloud()
						? m.cloud_sr06_operator()
						: m.sr06_operator()
					: (msg.target ?? '');
			return `${role} → ${m.sr06_forwarded_to({ target })}`;
		}
		if (msg.event === 'returned')
			return `${role} → ${m.sr06_returned_to({ target: msg.target ?? '' })}`;
		return role;
	}
	function name(msg: SupportRequestMessage): string {
		return mode === 'user' && msg.mine ? m.sr06_you() : msg.authorName;
	}
	function grantHref(msg: SupportRequestMessage): string {
		const q = new URLSearchParams({
			minutes: String(msg.remote?.minutes ?? 60),
			mode: msg.remote?.mode ?? 'read',
			ticket: String(r.number)
		});
		const tenants = msg.remote?.tenantIds?.length ? msg.remote.tenantIds : [r.tenantId];
		q.set('tenants', tenants.join(','));
		return `/help/remote?${q}`;
	}
	const released = (msg: SupportRequestMessage) => msg.audience === 'all';
</script>

<ol class="flex flex-col gap-3" aria-label={m.sr06_thread()}>
	{#each r.messages as msg (msg.id)}
		{#if msg.kind === 'event'}
			{@const red = msg.event === 'escalated' || msg.event?.startsWith('vendor_')}
			<li
				class="flex items-center gap-2.5 text-xs before:h-px before:flex-1 before:bg-line after:h-px after:flex-1 after:bg-line {red
					? 'text-lv-vendor'
					: 'text-[#6b7488]'}"
			>
				{#if msg.event === 'escalated' && mode === 'admin' && operator}
					<span>
						{when(msg.createdAt)} · {m.sr06_ev_escalated_op()}{vendorNo
							? ` → CON10ER ${vendorNo}`
							: ''}
					</span>
				{:else}
					<ArrowRight class="size-3 shrink-0" aria-hidden="true" />
					<span class="text-center">
						{eventText(msg, r.viewerLevel)} · {when(msg.createdAt)}
					</span>
				{/if}
			</li>
		{:else}
			{@const note = msg.kind === 'note'}
			{@const fromVendor = msg.kind === 'vendor' || msg.kind === 'remote_request'}
			{@const ours = mode === 'user' && msg.level !== 'user' && !fromVendor}
			<li
				class="overflow-hidden rounded-xl border {note
					? 'border-[#f3d58a] bg-[#fffbeb]'
					: fromVendor || msg.kind === 'to_vendor'
						? 'border-lv-vendor-line bg-white'
						: ours
							? 'border-line-strong bg-[#f6f9fe]'
							: 'border-line bg-white'}"
			>
				<div
					class="flex items-center gap-2.5 border-b px-3.5 py-2.5 text-[13px] {note
						? 'border-[#f3e3b5]'
						: ours
							? 'border-[#dce5f3]'
							: 'border-line-soft'}"
				>
					<span
						class="grid size-7 shrink-0 place-items-center rounded-full text-[10px] font-semibold text-white {fromVendor
							? 'bg-lv-vendor'
							: avatarClass(shown(msg).level)}"
						aria-hidden="true"
					>
						{initials(msg.authorName)}
					</span>
					<span class="flex min-w-0 flex-col gap-px">
						<b class="text-[13px]">{name(msg)}</b>
						<span class="truncate text-xs text-ink-faint">
							{mode === 'user' && msg.mine ? msg.authorName : sub(msg)}
						</span>
					</span>
					<span class="ml-auto text-xs whitespace-nowrap text-ink-faint">
						{when(msg.createdAt)}
					</span>
					{#if note}
						<span
							class="rounded-full bg-[#fef3c7] px-2 py-[3px] text-[11px] font-bold tracking-[.04em] text-[#92400e] uppercase"
						>
							{m.sr06_internal()}
						</span>
					{:else if fromVendor && mode === 'admin'}
						<span
							class="rounded-full bg-lv-vendor-bg px-2 py-[3px] text-[11px] font-bold tracking-[.04em] text-lv-vendor uppercase"
						>
							{m.sr06_from_vendor()}
						</span>
					{:else if msg.kind === 'to_vendor'}
						<span
							class="rounded-full bg-lv-vendor-bg px-2 py-[3px] text-[11px] font-bold tracking-[.04em] text-lv-vendor uppercase"
						>
							{m.sr06_to_vendor_badge()}
						</span>
					{/if}
				</div>
				<div class="px-4 pt-3 pb-3.5 text-[13.5px] leading-relaxed text-[#1f2937]">
					<p class="whitespace-pre-wrap">{msg.text}</p>
					{#if msg.files.length || (msg.id === firstId && mode === 'admin' && r.context) || msg.vendorFiles?.length}
						<div class="mt-2.5 flex flex-wrap gap-2">
							{#each msg.files as f (f.id)}
								{#if f.purged}
									<span
										class="inline-flex items-center gap-2 rounded-lg border border-line bg-white px-2.5 py-1.5 text-[12.5px] text-ink-faint"
									>
										<b class="font-semibold">{f.name}</b>{m.sr06_file_purged()}
									</span>
								{:else}
									<a
										href="{base}/files/{f.id}"
										class="inline-flex items-center gap-2 rounded-lg border border-line bg-white px-2.5 py-1.5 text-[12.5px] hover:border-line-strong"
									>
										{#if f.kind === 'bundle'}
											<Package class="size-[15px] text-brand-blue" aria-hidden="true" />
										{:else}
											<Eye class="size-[15px] text-brand-blue" aria-hidden="true" />
										{/if}
										<b class="font-semibold">{f.name}</b>
										<span class="text-ink-faint">{formatBytes(f.size)}</span>
									</a>
								{/if}
							{/each}
							{#each msg.vendorFiles ?? [] as f (f.id)}
								<a
									href="{base}/vendor-files/{f.id}"
									class="inline-flex items-center gap-2 rounded-lg border border-lv-vendor-line bg-white px-2.5 py-1.5 text-[12.5px]"
								>
									<Download class="size-[15px] text-lv-vendor" aria-hidden="true" />
									<b class="font-semibold">{f.name}</b>
									<span class="text-ink-faint">{formatBytes(f.size)}</span>
								</a>
							{/each}
							{#if msg.id === firstId && mode === 'admin' && r.context}
								<span
									class="inline-flex items-center gap-2 rounded-lg border border-line bg-white px-2.5 py-1.5 text-[12.5px]"
									title={(r.context.errors ?? []).join('\n')}
								>
									<Info class="size-[15px] text-ink-muted" aria-hidden="true" />
									<b class="font-semibold">{m.sr06_view_info()}</b>
									<span class="text-ink-faint">
										{[
											r.context.pageTitle || r.context.page
												? m.sr06_view_info_page({
														page:
															(r.context.pageTitle ?? r.context.page ?? '').split(' · ')[0] ?? ''
													})
												: '',
											r.context.version,
											r.context.errors?.length
												? r.context.errors.length === 1
													? m.sr06_view_info_error_one()
													: m.sr06_view_info_errors({ count: r.context.errors.length })
												: ''
										]
											.filter(Boolean)
											.join(' · ')}
									</span>
								</span>
							{/if}
						</div>
					{/if}
					{#if fromVendor && mode === 'admin' && operator}
						<div class="mt-2.5 flex flex-wrap items-center gap-2">
							{#if msg.kind === 'remote_request'}
								<a
									href={grantHref(msg)}
									class="btn btn-sm border border-lv-vendor bg-lv-vendor text-white hover:bg-[#9f1239]"
								>
									<Headset class="size-4" aria-hidden="true" />
									{m.sr06_grant({
										duration: durationShort(msg.remote?.minutes ?? 60),
										mode: msg.remote?.mode === 'write' ? m.sr06_grant_write() : m.sr06_grant_read()
									})}
								</a>
							{/if}
							{#if released(msg)}
								<span class="inline-flex items-center gap-1 text-xs text-success-ink">
									<Check class="size-3.5" aria-hidden="true" />{m.sr06_released({
										name: r.requesterName
									})}
								</span>
							{:else if msg.kind === 'vendor'}
								<button
									type="button"
									class="btn btn-neutral btn-sm"
									onclick={() => onrelease?.(msg)}
								>
									{m.sr06_release({ name: r.requesterName.split(' ')[0] ?? r.requesterName })}
								</button>
							{/if}
						</div>
					{/if}
				</div>
			</li>
		{/if}
	{/each}
</ol>
