<script lang="ts">
	import { Headset } from '@lucide/svelte';
	import HelpCard from './HelpCard.svelte';
	import LevelIcon from '../settings/LevelIcon.svelte';
	import { meCloud } from '#lib/cloud.svelte.ts';
	import { m } from '#lib/i18n.ts';

	// Fernsupport (0.6.0): the vendor connects only with a grant of this server, limited in time
	// and always possible to disconnect. The grant itself is on the tab Fernsupport.
</script>

<HelpCard
	icon={Headset}
	id="help-remote"
	title={m.ia06_remote()}
	text={meCloud() ? m.cloud_remote_text() : m.ia06_remote_text()}
>
	<div
		class="flex flex-wrap items-center gap-3 rounded-[10px] border border-lv-vendor-line bg-lv-vendor-bg p-3.5"
	>
		<LevelIcon level="vendor" size="lg" />
		<p class="min-w-48 flex-1 text-[13px] leading-relaxed">
			{m.rs06_card_a()} <b>{m.rs06_card_you()}</b>
			{m.rs06_card_b()}
		</p>
		<a
			href="/help/remote"
			class="btn shrink-0 border-lv-vendor bg-white font-semibold text-lv-vendor hover:bg-lv-vendor-bg"
		>
			{m.rs06_card_open()}
		</a>
	</div>
</HelpCard>
