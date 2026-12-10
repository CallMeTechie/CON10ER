<script lang="ts" module>
	import type { ScheduleChoice } from '#lib/approvals.svelte.ts';

	export interface TimeChoice {
		mode: ScheduleChoice['mode'];
		choice: ScheduleChoice;
		/** Planned start (ISO) for windows and a chosen time. */
		start?: string;
		valid: boolean;
		/** "Immediately" outside a window that needs a second approval. */
		needsSecond: boolean;
	}
</script>

<script lang="ts">
	import { clockTime, untilText, whenText, type ScheduleOptions } from '#lib/approvals.svelte.ts';
	import { m } from '#lib/i18n.ts';

	let {
		options: o,
		now,
		manageWindows = false,
		disabled = false,
		locked,
		value = $bindable()
	}: {
		options: ScheduleOptions;
		now: number;
		manageWindows?: boolean;
		disabled?: boolean;
		/** The choice of the first approver, shown read-only. */
		locked?: { mode: ScheduleChoice['mode']; windowId?: string; at?: string };
		value?: TimeChoice;
	} = $props();

	const name = $props.id();
	const windows = $derived(o.windows.slice(0, 2));

	function initial(): string {
		if (locked) {
			if (locked.mode === 'window' && locked.windowId) return `win:${locked.windowId}`;
			return locked.mode === 'at' ? 'at' : 'now';
		}
		if (o.inWindow || !o.windows.length) return o.immediateAllowed ? 'now' : 'at';
		return `win:${o.windows[0]?.windowId}`;
	}

	let sel = $state('');
	let at = $state('');
	$effect.pre(() => {
		if (!sel) {
			sel = initial();
			if (locked?.at) {
				const d = new Date(locked.at);
				d.setMinutes(d.getMinutes() - d.getTimezoneOffset());
				at = d.toISOString().slice(0, 16);
			}
		}
	});

	const tz = $derived(o.timezone);

	$effect(() => {
		if (sel === 'now') {
			const second = o.immediateNeedsSecond && !o.inWindow;
			value = {
				mode: 'immediate',
				choice: { mode: 'immediate' },
				valid: o.immediateAllowed,
				needsSecond: second
			};
		} else if (sel === 'at') {
			const d = at ? new Date(at) : undefined;
			const ok = !!d && !Number.isNaN(d.getTime()) && d.getTime() > Date.now() - 60000;
			value = {
				mode: 'at',
				choice: { mode: 'at', at: ok && d ? d.toISOString() : undefined },
				start: ok && d ? d.toISOString() : undefined,
				valid: ok,
				needsSecond: false
			};
		} else {
			const id = sel.slice(4);
			const w = o.windows.find((x) => x.windowId === id);
			value = {
				mode: 'window',
				choice: { mode: 'window', windowId: id },
				start: w?.start,
				valid: !!w,
				needsSecond: false
			};
		}
	});

	const nowHint = $derived.by(() => {
		if (o.inWindow && o.current) {
			return m.asst2_now_in_window({
				name: o.current.windowName,
				end: clockTime(o.current.end, tz)
			});
		}
		if (!o.immediateAllowed) return m.asst2_now_forbidden();
		if (o.immediateNeedsSecond) return m.asst2_now_needs_second();
		return o.windowsApply ? m.asst2_now_outside() : m.asst2_now_no_windows();
	});
	const nowWarn = $derived(!o.inWindow && o.windowsApply);

	const box = (on: boolean) =>
		on
			? 'border-2 border-brand-blue bg-[#f4f7fc] px-[11px] py-[9px]'
			: 'border border-line px-3 py-2.5';
</script>

<div class="flex flex-col gap-2.5 border-t border-line px-4 py-3.5">
	<div class="flex items-center justify-between gap-2">
		<span class="text-[13px] font-semibold" id="{name}-label">{m.asst2_time_title()}</span>
		{#if manageWindows}
			<a
				href="/settings?tab=assistant&sub=rules"
				class="text-xs font-semibold text-brand-blue hover:underline"
			>
				{m.asst2_manage_windows()}
			</a>
		{/if}
	</div>
	<div
		role="radiogroup"
		aria-labelledby="{name}-label"
		class="grid gap-2 sm:grid-cols-2"
		data-testid="plan-time"
	>
		<label
			class="flex items-start gap-2.5 rounded-lg text-[13px] {box(
				sel === 'now'
			)} {!o.immediateAllowed ? 'opacity-60' : ''}"
		>
			<input
				type="radio"
				{name}
				value="now"
				class="mt-0.5 accent-brand-blue"
				bind:group={sel}
				disabled={disabled || !!locked || !o.immediateAllowed}
			/>
			<span class="flex flex-col gap-0.5">
				<b class="font-semibold">{m.asst2_now()}</b>
				<span class="text-xs {nowWarn ? 'text-[#92400e]' : 'text-ink-muted'}">{nowHint}</span>
			</span>
		</label>
		{#each windows as w, i (w.windowId)}
			<label
				class="flex items-start gap-2.5 rounded-lg text-[13px] {box(sel === `win:${w.windowId}`)}"
			>
				<input
					type="radio"
					{name}
					value="win:{w.windowId}"
					class="mt-0.5 accent-brand-blue"
					bind:group={sel}
					disabled={disabled || !!locked}
				/>
				<span class="flex flex-col gap-0.5">
					<b class="font-semibold">
						{i === 0
							? m.asst2_window_option({ when: whenText(w.start, now, tz), name: w.windowName })
							: m.asst2_window_option_short({
									when: whenText(w.start, now, tz),
									name: w.windowName
								})}
					</b>
					<span class="text-xs text-ink-muted">
						{`${clockTime(w.start, tz)}–${clockTime(w.end, tz)}${i === 0 ? ` · ${untilText(w.start, now)}` : ''}`}
					</span>
				</span>
			</label>
		{/each}
		<label class="flex items-start gap-2.5 rounded-lg text-[13px] {box(sel === 'at')}">
			<input
				type="radio"
				{name}
				value="at"
				class="mt-0.5 accent-brand-blue"
				bind:group={sel}
				disabled={disabled || !!locked}
			/>
			<span class="flex flex-col gap-0.5">
				<b class="font-semibold">{m.asst2_custom()}</b>
				<span class="text-xs text-ink-muted">{m.asst2_custom_hint()}</span>
			</span>
		</label>
	</div>
	{#if sel === 'at'}
		<label class="flex items-center gap-2 text-[13px]">
			<span class="text-ink-muted">{m.asst2_custom_label()}</span>
			<input
				type="datetime-local"
				class="input h-9 w-auto"
				bind:value={at}
				disabled={disabled || !!locked}
			/>
		</label>
	{/if}
	{#if sel.startsWith('win:')}
		<p class="text-xs text-ink-muted">{m.asst2_window_note()}</p>
	{:else if sel === 'at'}
		<p class="text-xs text-ink-muted">{m.asst2_custom_note()}</p>
	{/if}
</div>
