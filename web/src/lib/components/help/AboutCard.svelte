<script lang="ts">
	import { Info } from '@lucide/svelte';
	import HelpCard from './HelpCard.svelte';
	import { api, call } from '#lib/api/client.ts';
	import { SUPPORT_EMAIL, VENDOR_SITE } from '#lib/help-support.ts';
	import { editionName, licenseInfo } from '#lib/license.svelte.ts';
	import { formatDateTime, m } from '#lib/i18n.ts';
	import type { components } from '../../api/schema';

	// Über CON10ER: version and build of this server, edition and vendor.
	let { details = false }: { details?: boolean } = $props();
	let info = $state<components['schemas']['SystemInfo'] | undefined>();
	$effect(() => {
		call(api.GET('/system/info')).then(
			(i) => (info = i),
			() => undefined
		);
	});
</script>

<HelpCard icon={Info} id="help-about" title={m.ia06_help_tab_about()} text={m.ia06_about_text()}>
	<dl class="grid grid-cols-[110px_1fr] gap-x-3 gap-y-2 text-[13.5px]">
		<dt class="text-ink-muted">{m.ia06_about_version()}</dt>
		<dd>{info?.version ?? '…'}</dd>
		<dt class="text-ink-muted">{m.ia06_about_edition()}</dt>
		<dd>{editionName(licenseInfo.edition)}</dd>
		<dt class="text-ink-muted">{m.ia06_about_vendor()}</dt>
		<dd>
			CON10ER ·
			<a href="https://{VENDOR_SITE}" class="text-brand-blue hover:underline" rel="noopener">
				{VENDOR_SITE}
			</a>
		</dd>
		{#if details && info}
			<dt class="text-ink-muted">{m.ia06_about_commit()}</dt>
			<dd class="font-mono text-[13px]">{info.commit || '–'}</dd>
			<dt class="text-ink-muted">{m.ia06_about_build()}</dt>
			<dd>{info.buildDate || '–'}</dd>
			<dt class="text-ink-muted">{m.ia06_about_go()}</dt>
			<dd>{info.goVersion}</dd>
			<dt class="text-ink-muted">{m.ia06_about_started()}</dt>
			<dd>{formatDateTime(info.startedAt)}</dd>
			<dt class="text-ink-muted">{m.ia06_contact_email()}</dt>
			<dd>
				<a href="mailto:{SUPPORT_EMAIL}" class="text-brand-blue hover:underline">{SUPPORT_EMAIL}</a>
			</dd>
		{/if}
	</dl>
</HelpCard>
