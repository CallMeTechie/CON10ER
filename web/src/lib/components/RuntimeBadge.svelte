<script lang="ts">
	import type { Environment } from '#lib/api/client.ts';
	import { BADGE_CLASS, badgeKind, badgeLabel, type BadgeKind } from '#lib/runtimes.ts';

	let {
		env,
		kind,
		plain = false
	}: {
		/** The environment whose runtime is shown. */
		env?: Pick<Environment, 'runtime' | 'connection' | 'kind'>;
		/** A fixed badge instead (e.g. on the "Host hinzufügen" cards). */
		kind?: BadgeKind;
		/** The lighter chip of the platform list (M31): regular weight, 12px. */
		plain?: boolean;
	} = $props();

	const k = $derived(kind ?? (env ? badgeKind(env) : 'docker'));
</script>

<span
	class="inline-block shrink-0 {plain
		? 'rounded-md px-2 py-0.5 text-xs whitespace-nowrap'
		: 'rounded px-1.5 py-0.5 text-[11px] leading-4 font-bold'} {BADGE_CLASS[k]}"
>
	{badgeLabel(k)}
</span>
