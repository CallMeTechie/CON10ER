<script lang="ts">
	import { Settings } from '@lucide/svelte';
	import Notice from '../Notice.svelte';
	import { assistantAutonomy } from '#lib/assistantautonomy.svelte.ts';
	import { m } from '#lib/i18n.ts';

	/** Shown once to people who knew the assistant before it worked on its own. */
</script>

{#if assistantAutonomy.value?.noticePending}
	<div data-testid="autonomy-notice">
		<Notice kind="info" title={m.asst_level_notice_title()}>
			<span class="block">{m.asst_level_notice_text()}</span>
			<span class="mt-2 flex flex-wrap gap-2">
				<button
					type="button"
					class="btn btn-secondary btn-sm"
					onclick={() => (assistantAutonomy.open = true)}
				>
					<Settings class="size-3.5" aria-hidden="true" />{m.asst_level_notice_settings()}
				</button>
				<button
					type="button"
					class="btn btn-ghost btn-sm"
					onclick={() => void assistantAutonomy.noticeSeen()}
				>
					{m.asst_level_notice_ok()}
				</button>
			</span>
		</Notice>
	</div>
{/if}
