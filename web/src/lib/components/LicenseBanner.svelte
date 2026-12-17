<script lang="ts">
	import { page } from '$app/state';
	import Notice from './Notice.svelte';
	import { licenseInfo } from '#lib/license.svelte.ts';
	import { formatDay } from '#lib/sysupdate.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import { getLocale, m } from '#lib/i18n.ts';

	// Says why Pro functions are (about to be) locked: grace period, expired, invalid.
	const s = $derived(licenseInfo.summary);
	const until = $derived(formatDay(s?.graceUntil));
	const onLicensePage = $derived(
		page.url.pathname === '/settings' && page.url.searchParams.get('tab') === 'license'
	);
	// End of support of the vendor (verified EOL file): for those who run the server.
	const eol = $derived(
		s?.eol && !onLicensePage && session.canAny(['settings:manage', 'system:update'])
			? getLocale().startsWith('en')
				? s.eol.en
				: s.eol.de
			: ''
	);
	const showLink = $derived(
		session.can('settings:manage') &&
			!(page.url.pathname === '/settings' && page.url.searchParams.get('tab') === 'license')
	);
</script>

{#if s && (s.state === 'grace' || s.state === 'expired' || s.state === 'invalid' || s.state === 'unverified')}
	<div class="mb-5">
		<Notice
			kind={s.state === 'grace' || s.state === 'unverified' ? 'warning' : 'error'}
			title={s.state === 'grace' ? m.lic_banner_grace_title() : m.lic_banner_expired_title()}
		>
			{#if s.state === 'grace'}
				{s.reason === 'licence_expired'
					? m.lic_banner_grace_licence({ until })
					: m.lic_banner_grace_token({ until })}
			{:else if s.state === 'expired'}
				{m.lic_banner_expired({ until })}
			{:else if s.state === 'invalid'}
				{m.lic_banner_invalid()}
			{:else}
				{m.lic_banner_unverified()}
			{/if}
			{#if showLink}
				<a href="/settings?tab=license" class="font-semibold text-brand-blue underline">
					{m.lic_banner_link()}
				</a>
			{/if}
		</Notice>
	</div>
{/if}

{#if eol}
	<div class="mb-5">
		<Notice kind="warning" title={m.lics_banner_eol_title()}>
			{eol}
			{#if showLink}
				<a href="/settings?tab=license" class="font-semibold text-brand-blue underline">
					{m.lic_banner_link()}
				</a>
			{/if}
		</Notice>
	</div>
{/if}
