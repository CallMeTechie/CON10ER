<script lang="ts">
	import { Headset } from '@lucide/svelte';
	import HelpCard from './HelpCard.svelte';
	import LevelIcon from '../settings/LevelIcon.svelte';
	import { m } from '#lib/i18n.ts';

	// Fernsupport (wave C): the vendor connects only with a release by the operator. Until it is
	// built, the card says so; there is no button that does nothing.
</script>

<HelpCard icon={Headset} id="help-remote" title={m.ia06_remote()} text={m.ia06_remote_text()}>
	<div
		class="flex items-start gap-2.5 rounded-[10px] border border-lv-vendor-line bg-lv-vendor-bg p-3.5"
	>
		<LevelIcon level="vendor" />
		<p class="flex-1 text-[13px] leading-relaxed">{m.ia06_remote_soon()}</p>
		<span
			class="shrink-0 rounded-full border border-lv-vendor px-2.5 py-0.5 text-xs font-semibold text-lv-vendor"
		>
			{m.ia06_remote_soon_badge()}
		</span>
	</div>
</HelpCard>
