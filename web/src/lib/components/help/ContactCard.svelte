<script lang="ts">
	import { Mail } from '@lucide/svelte';
	import HelpCard from './HelpCard.svelte';
	import { api, call } from '#lib/api/client.ts';
	import { SUPPORT_EMAIL } from '#lib/help-support.ts';
	import { editionName, licenseInfo } from '#lib/license.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import { m } from '#lib/i18n.ts';

	// Kontakt (0.6.0): e-mail only. The licence and the installation ID help the vendor find
	// the customer; the ID is shown to those who may read the licence.
	let installationId = $state('');
	$effect(() => {
		if (!session.can('settings:manage')) return;
		call(api.GET('/license')).then(
			(l) => (installationId = l.installationId),
			() => undefined
		);
	});
	const shortId = $derived(
		installationId.length > 16
			? `${installationId.slice(0, 8)}…${installationId.slice(-4)}`
			: installationId
	);
</script>

<HelpCard
	icon={Mail}
	id="help-contact"
	title={m.ia06_help_tab_contact()}
	text={m.ia06_contact_text()}
>
	<dl class="grid grid-cols-[110px_1fr] gap-x-3 gap-y-2 text-[13.5px]">
		<dt class="text-ink-muted">{m.ia06_contact_email()}</dt>
		<dd>
			<a href="mailto:{SUPPORT_EMAIL}" class="font-semibold text-brand-blue hover:underline">
				{SUPPORT_EMAIL}
			</a>
		</dd>
		<dt class="text-ink-muted">{m.ia06_contact_answer()}</dt>
		<dd>{m.ia06_contact_answer_text()}</dd>
		<dt class="text-ink-muted">{m.ia06_contact_license()}</dt>
		<dd class="flex flex-wrap items-center gap-1.5">
			{editionName(licenseInfo.edition)}
			{#if shortId}
				· {m.ia06_contact_installation()}
				<code
					class="rounded border border-line bg-page px-1.5 font-mono text-xs"
					title={installationId}
				>
					{shortId}
				</code>
			{/if}
		</dd>
	</dl>
	<p class="text-xs text-ink-faint">{m.ia06_contact_hint()}</p>
</HelpCard>
