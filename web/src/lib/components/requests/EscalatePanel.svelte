<script lang="ts">
	import { Download, Headset, Info, KeyRound } from '@lucide/svelte';
	import LevelIcon from '../settings/LevelIcon.svelte';
	import Modal from '../Modal.svelte';
	import Notice from '../Notice.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { meCloud } from '#lib/cloud.svelte.ts';
	import { m } from '#lib/i18n.ts';
	import { planName, type SupportRequest, type VendorSupport } from '#lib/supportrequests.ts';

	/**
	 * "An Hersteller weitergeben" (0.6.0): only the operator with a paid licence and online. What
	 * goes along is chosen here: the history (internal notes only one by one), the support bundle,
	 * the names, the attachments. Community and offline installations get the support page, the
	 * e-mail address and the support bundle instead.
	 */
	let {
		request: r,
		vendor,
		oncancel,
		ondone
	}: {
		request: SupportRequest;
		vendor: VendorSupport;
		oncancel: () => void;
		ondone: (r: SupportRequest) => void;
	} = $props();

	const history = $derived(r.messages.filter((x) => x.kind === 'message'));
	const notes = $derived(r.messages.filter((x) => x.kind === 'note'));
	const uploads = $derived(
		r.messages.flatMap((x) => x.files.filter((f) => f.kind === 'upload' && !f.purged))
	);
	const people = $derived([...new Set(history.map((x) => x.authorName.split(' ')[0]))]);

	let withHistory = $state(true);
	let pickedNotes = $state<string[]>([]);
	let bundle = $state(true);
	let names = $state(false);
	let files = $state(false);
	let text = $state('');
	let priority = $state<'normal' | 'high'>('normal');
	let notify = $state(true);
	let busy = $state(false);
	let failure = $state('');
	let previewOpen = $state(false);
	let preview = $state<{ name: string; content: string }[]>([]);

	async function showPreview() {
		previewOpen = true;
		try {
			const p = await call(
				api.POST('/support/bundle/preview', {
					body: { logs: true, status: true, settings: true, inventory: true }
				})
			);
			preview = p.files.map((f) => ({ name: f.name, content: f.content }));
		} catch (err) {
			preview = [{ name: '', content: errorMessage(err) }];
		}
	}

	async function send() {
		busy = true;
		failure = '';
		try {
			const out = await call(
				api.POST('/support/requests/{number}/escalate', {
					params: { path: { number: String(r.number) } },
					body: {
						text: text.trim(),
						messageIds: [...(withHistory ? history.map((x) => x.id) : []), ...pickedNotes],
						bundle,
						names,
						fileIds: files ? uploads.map((f) => f.id) : [],
						priority,
						notify
					}
				})
			);
			ondone(out);
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}
	const plan = $derived(planName(vendor.plan, vendor.edition));
	const by = $derived(r.providerName ?? (meCloud() ? m.cloud_sr06_operator() : m.sr06_operator()));
	const lower = $derived(
		[
			...new Set(history.filter((x) => x.level !== 'server').map((x) => x.authorName.split(' ')[0]))
		].join(m.sr06_and())
	);
</script>

<section
	class="card flex flex-col gap-3.5 border-2! border-lv-vendor! px-5 py-[18px]"
	aria-labelledby="esc-title"
>
	<div class="flex items-center gap-2.5">
		<span class="grid size-[30px] shrink-0 place-items-center rounded-lg bg-lv-vendor text-white">
			<Headset class="size-4" aria-hidden="true" />
		</span>
		<div class="flex min-w-0 flex-1 flex-col gap-0.5">
			<b id="esc-title" class="text-[15px] text-lv-vendor">{m.sr06_escalate()}</b>
			<span class="text-xs text-ink-muted">{m.sr06_vendor_line({ host: vendor.host })}</span>
		</div>
		<span
			class="inline-flex items-center gap-[7px] rounded-full border border-lv-vendor-line bg-lv-vendor-bg py-1 pr-2.5 pl-1.5 text-[12.5px] font-semibold text-lv-vendor"
		>
			<LevelIcon level="vendor" size="sm" />{m.sr06_vendor_support()}
		</span>
	</div>

	{#if !vendor.eligible}
		<Notice kind={vendor.reason === 'offline' ? 'warning' : 'info'}>
			{#if vendor.reason === 'offline'}
				{m.sr06_offline()}
			{:else if vendor.reason === 'refused' && vendor.message}
				{vendor.message}
			{:else}
				{m.sr06_community()}
			{/if}
			<span class="mt-2 flex flex-wrap gap-2">
				<a class="btn btn-secondary btn-sm" href={vendor.supportUrl} target="_blank" rel="noopener">
					{m.sr06_support_page()}
				</a>
				<a class="btn btn-secondary btn-sm" href="mailto:{vendor.supportEmail}">
					{vendor.supportEmail}
				</a>
				<a class="btn btn-secondary btn-sm" href="/help/package">
					<Download class="size-3.5" aria-hidden="true" />{m.sr06_download_bundle()}
				</a>
			</span>
		</Notice>
		<div>
			<button type="button" class="btn btn-neutral" onclick={oncancel}>{m.common_cancel()}</button>
		</div>
	{:else}
		<div
			class="flex flex-wrap items-center gap-2.5 rounded-[9px] border border-line-soft bg-brand-light px-3 py-2.5 text-[13px]"
		>
			<KeyRound class="size-4 text-success-ink" aria-hidden="true" />
			<span>
				{m.sr06_license()} <b>{plan}</b>{#if vendor.keyMasked}
					· <span class="font-mono text-xs">{vendor.keyMasked}</span>{/if}
				· {m.sr06_license_valid()} · {m.sr06_answer_in()}
				<b>{m.sr06_business_hours({ n: vendor.responseHours ?? 4 })}</b>
			</span>
		</div>

		<fieldset class="flex flex-col gap-2.5">
			<legend class="mb-2.5 text-xs font-semibold text-ink-muted">{m.sr06_what_goes()}</legend>
			<label class="flex items-start gap-2.5">
				<input type="checkbox" class="mt-0.5 size-4 accent-brand-blue" bind:checked={withHistory} />
				<span class="flex flex-col gap-0.5">
					<span class="text-[13px]">
						{m.sr06_with_history({ people: people.join(m.sr06_and()), count: history.length })}
					</span>
					<span class="text-xs text-ink-faint">{m.sr06_with_history_hint()}</span>
				</span>
			</label>
			{#each notes as n (n.id)}
				<label class="ml-6 flex items-start gap-2.5">
					<input
						type="checkbox"
						class="mt-0.5 size-4 accent-brand-blue"
						value={n.id}
						bind:group={pickedNotes}
					/>
					<span class="text-[13px]">
						{m.sr06_with_note({ who: n.authorName })}
						<span class="text-ink-faint">
							„{n.text.slice(0, 80)}{n.text.length > 80 ? '…' : ''}“
						</span>
					</span>
				</label>
			{/each}
			<label class="flex items-start gap-2.5">
				<input type="checkbox" class="mt-0.5 size-4 accent-brand-blue" bind:checked={bundle} />
				<span class="flex flex-col gap-0.5">
					<span class="text-[13px]">
						{m.sr06_with_bundle()}
						<button
							type="button"
							class="text-xs font-semibold text-brand-blue hover:underline"
							onclick={showPreview}
						>
							{m.sr06_look()}
						</button>
					</span>
					<span class="text-xs text-ink-faint">{m.sr06_with_bundle_hint()}</span>
				</span>
			</label>
			<label class="flex items-start gap-2.5">
				<input type="checkbox" class="mt-0.5 size-4 accent-brand-blue" bind:checked={names} />
				<span class="flex flex-col gap-0.5">
					<span class="text-[13px]">{m.sr06_with_names()}</span>
					<span class="text-xs text-ink-faint">{m.sr06_with_names_hint()}</span>
				</span>
			</label>
			{#if uploads.length}
				<label class="flex items-start gap-2.5">
					<input type="checkbox" class="mt-0.5 size-4 accent-brand-blue" bind:checked={files} />
					<span class="text-[13px]">
						{m.sr06_with_files({ names: uploads.map((f) => f.name).join(', ') })}
					</span>
				</label>
			{/if}
		</fieldset>

		<label class="flex flex-col gap-1.5">
			<span class="text-xs font-semibold text-ink-muted">{m.sr06_msg_to_vendor()}</span>
			<textarea
				class="input h-auto! min-h-[70px] rounded-[10px] border-line-strong px-3.5 py-3 text-[13.5px] leading-relaxed"
				rows="3"
				maxlength="20000"
				bind:value={text}></textarea>
		</label>

		<div class="flex flex-wrap items-center gap-4">
			<span class="flex items-center gap-2 text-[13px]">
				<span class="text-xs font-semibold text-ink-muted">{m.sr06_priority()}</span>
				<span
					class="inline-flex gap-0.5 rounded-[9px] border border-line bg-[#f1f3f7] p-0.5"
					role="radiogroup"
					aria-label={m.sr06_priority()}
				>
					{#each [['normal', m.sr06_urgency_normal()], ['high', m.sr06_prio_high()]] as [v, label] (v)}
						<button
							type="button"
							role="radio"
							aria-checked={priority === v}
							class="rounded-[7px] px-2.5 py-1 text-[13px] {priority === v
								? `bg-white font-semibold shadow-sm ${v === 'high' ? 'text-[#b42318]' : 'text-ink'}`
								: 'font-medium text-ink-muted'}"
							onclick={() => (priority = v as typeof priority)}
						>
							{label}
						</button>
					{/each}
				</span>
			</span>
			{#if lower}
				<label class="flex items-center gap-2.5 text-[13px]">
					<input type="checkbox" class="size-4 accent-brand-blue" bind:checked={notify} />
					{m.sr06_notify_lower({ people: lower, org: by })}
				</label>
			{/if}
		</div>

		{#if failure}<Notice kind="error">{failure}</Notice>{/if}
		<div class="flex flex-wrap items-center gap-2.5">
			<button
				type="button"
				class="btn border border-lv-vendor bg-lv-vendor text-white hover:bg-[#9f1239]"
				disabled={busy || !text.trim()}
				onclick={send}
			>
				<Headset class="size-4" aria-hidden="true" />{m.sr06_send_vendor()}
			</button>
			<button type="button" class="btn btn-neutral" onclick={oncancel}>{m.common_cancel()}</button>
			<span class="flex-1 text-right text-xs text-ink-faint">
				{m.sr06_becomes_request({ host: vendor.host })}
			</span>
		</div>
		<p
			class="flex gap-2.5 rounded-[9px] border border-lv-vendor-line bg-lv-vendor-bg px-3 py-2.5 text-[12.5px] leading-normal"
		>
			<Info class="mt-0.5 size-4 shrink-0 text-lv-vendor" aria-hidden="true" />
			<span>
				{m.sr06_after_a()} <b>{m.sr06_status_vendor()}</b>{m.sr06_after_b({
					name: r.requesterName.split(' ')[0] ?? ''
				})}
			</span>
		</p>
	{/if}
</section>

<Modal bind:open={previewOpen} title={m.sr06_with_bundle()} size="wide">
	<div class="flex max-h-[60vh] flex-col gap-3 overflow-auto">
		{#each preview as f, i (i)}
			<div>
				{#if f.name}<b class="text-[13px]">{f.name}</b>{/if}
				<pre
					class="mt-1 max-h-64 overflow-auto rounded-lg bg-term p-3 text-xs text-term-ink">{f.content}</pre>
			</div>
		{/each}
	</div>
</Modal>
