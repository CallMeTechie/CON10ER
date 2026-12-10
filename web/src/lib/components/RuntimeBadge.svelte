<script lang="ts">
	import type { Environment } from '#lib/api/client.ts';
	import { BADGE_CLASS, badgeKind, badgeLabel, type BadgeKind } from '#lib/runtimes.ts';

	let {
		env,
		kind
	}: {
		/** The environment whose runtime is shown. */
		env?: Pick<Environment, 'runtime' | 'connection' | 'kind'>;
		/** A fixed badge instead (e.g. on the "Host hinzufügen" cards). */
		kind?: BadgeKind;
	} = $props();

	const k = $derived(kind ?? (env ? badgeKind(env) : 'docker'));
</script>

<span
	class="inline-block shrink-0 rounded px-1.5 py-0.5 text-[11px] leading-4 font-bold {BADGE_CLASS[
		k
	]}"
>
	{badgeLabel(k)}
</span>
