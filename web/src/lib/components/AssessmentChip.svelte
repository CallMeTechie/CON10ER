<script lang="ts">
	import type { components } from '#lib/api/schema.d.ts';
	import { headlineLabel, headlineTone } from '#lib/assessment.ts';
	import StatusChip from './StatusChip.svelte';

	/** Short result of a scan for lists: is there something to do? */
	let { brief }: { brief: components['schemas']['AssessmentBrief'] } = $props();
</script>

<StatusChip small tone={headlineTone[brief.headline]} label={headlineLabel(brief.headline)} />
