<script lang="ts">
	import CloudBanner from '#lib/components/cloud/CloudBanner.svelte';
	import PlanLimitDialog from '#lib/components/cloud/PlanLimitDialog.svelte';
	import TenantBadge from '#lib/components/tenants/TenantBadge.svelte';
	import { meCloud, planShort } from '#lib/cloud.svelte.ts';
	import { meTenant } from '#lib/tenants.ts';
	import { shownId } from '#lib/cloudenv.ts';
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import HelpPanel from '#lib/components/HelpPanel.svelte';
	import AssistantDock from '#lib/components/assistant/AssistantDock.svelte';
	import AssistantWorkingBanner from '#lib/components/assistant/AssistantWorkingBanner.svelte';
	import AssistantOffBanner from '#lib/components/AssistantOffBanner.svelte';
	import EmailLoginNotice from '#lib/components/EmailLoginNotice.svelte';
	import EmailMissingBanner from '#lib/components/EmailMissingBanner.svelte';
	import LicenseBanner from '#lib/components/LicenseBanner.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import Sidebar from '#lib/components/Sidebar.svelte';
	import StepUpDialog from '#lib/components/StepUpDialog.svelte';
	import Topbar from '#lib/components/Topbar.svelte';
	import ViewFrameBar from '#lib/components/settings/ViewFrameBar.svelte';
	import ViewAsBanner from '#lib/components/viewas/ViewAsBanner.svelte';
	import ViewAsShell from '#lib/components/viewas/ViewAsShell.svelte';
	import { LEVELS } from '#lib/settings-nav.ts';
	import { viewFrame } from '#lib/viewframe.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import { licenseInfo } from '#lib/license.svelte.ts';
	import { usePolling } from '#lib/polling.svelte.ts';
	import { helpForPath } from '#lib/help.ts';
	import { helpPanel } from '#lib/helppanel.svelte.ts';
	import { assistantDock } from '#lib/assistantdock.svelte.ts';
	import { assistantState, environmentSelection, isEnvPage, shellData } from '#lib/shell.svelte.ts';
	import { m } from '#lib/i18n.ts';
	import { rememberPage } from '#lib/supportrequests.ts';
	import { installTruncationTitles } from '#lib/truncation.ts';
	import type { LayoutProps } from './$types';

	let { children }: LayoutProps = $props();

	let mobileNav = $state(false);
	/**
	 * The dock (assistant and help) takes room next to the page while enough is left
	 * for it (PAGE_MIN in assistantdock.svelte.ts), otherwise it lies over the page.
	 */
	const docked = $derived(
		assistantDock.open &&
			!assistantDock.collapsed &&
			!assistantDock.overlay &&
			!page.url.pathname.startsWith('/assistant') &&
			(assistantDock.tab === 'help' ? !!helpPanel.ref : session.canAssistant)
	);
	let drawer: HTMLDialogElement | undefined = $state();

	$effect(() => {
		if (!drawer) return;
		if (mobileNav && !drawer.open) drawer.showModal();
		if (!mobileNav && drawer.open) drawer.close();
	});

	// Counters of the sidebar and the state of the assistant card.
	usePolling(() => shellData.refresh(), 30_000);
	usePolling(() => assistantState.refresh(), 30_000);
	usePolling(() => licenseInfo.refresh(), 300_000);

	// A host picked on a list page becomes the sidebar's choice as well.
	$effect(() => {
		const param = page.url.searchParams.get('env');
		const env = param && shownId(shellData.environments, param);
		if (env && isEnvPage(page.url.pathname) && env !== environmentSelection.id) {
			environmentSelection.set(env);
		}
	});

	// The page a support request was asked from ("Was ich gerade sehe", 0.6.0).
	$effect(() => {
		const path = page.url.pathname;
		const t = setTimeout(() => rememberPage(path, document.title), 400);
		return () => clearTimeout(t);
	});

	// Close the mobile navigation after every navigation. The dock stays open
	// (0.8.0); the help of a page follows to the next page.
	let lastPath = '';
	$effect(() => {
		const path = page.url.pathname;
		mobileNav = false;
		if (path === lastPath) return;
		lastPath = path;
		if (helpPanel.modal) helpPanel.close();
		if (helpPanel.source.startsWith('page:')) {
			const ref = helpForPath(path);
			if (ref) {
				helpPanel.ref = ref;
				helpPanel.source = `page:${ref}`;
			} else if (assistantDock.tab === 'help') helpPanel.close();
		}
	});

	// Text cut off with an ellipsis shows its full text as a tooltip.
	$effect(() => installTruncationTitles());

	// "?" opens the help for the current page (or the handbook when there is none).
	$effect(() => {
		const onKey = (e: KeyboardEvent) => {
			if (e.key !== '?' || e.ctrlKey || e.metaKey || e.altKey || e.defaultPrevented) return;
			const t = e.target as HTMLElement | null;
			if (t?.closest('input, textarea, select, [contenteditable="true"], .cm-editor, .xterm'))
				return;
			if (document.querySelector('dialog:modal')) return;
			e.preventDefault();
			const ref = helpForPath(page.url.pathname);
			if (ref && !page.url.pathname.startsWith('/handbook')) helpPanel.show(`page:${ref}`, ref);
			else void goto('/handbook');
		};
		window.addEventListener('keydown', onKey);
		return () => window.removeEventListener('keydown', onKey);
	});
</script>

<a
	href="#main"
	class="sr-only z-50 rounded-md bg-brand-blue px-3 py-2 text-white focus:not-sr-only focus:fixed focus:top-2 focus:left-2"
>
	{m.skip_to_content()}
</a>

<!-- A borrowed view (waves B and C) gets a frame in the colour of its level. -->
<!-- In a borrowed view the frame fills exactly the window: the bar stays on
     top, sidebar and page scroll inside it (no page taller than the screen). -->
<div
	class={viewFrame.current
		? `flex h-dvh flex-col overflow-hidden border-[6px] ${LEVELS[viewFrame.current.level].frame}`
		: ''}
>
	<ViewFrameBar />
	<div class={viewFrame.current ? 'flex min-h-0 flex-1 bg-page' : 'flex min-h-screen bg-page'}>
		<!-- The dark column runs the full page height; the sidebar itself stays in view. -->
		<aside
			class="hidden w-62 shrink-0 bg-nav md:block {viewFrame.current ? 'overflow-y-auto' : ''}"
		>
			<div class={viewFrame.current ? 'h-full' : 'sticky top-0 h-screen'}><Sidebar /></div>
		</aside>

		<dialog
			bind:this={drawer}
			id="mobile-nav"
			class="m-0 h-full max-h-none w-72 max-w-[85vw] bg-nav p-0 md:hidden"
			aria-label={m.nav_main_label()}
			onclose={() => (mobileNav = false)}
		>
			<Sidebar onnavigate={() => (mobileNav = false)} />
		</dialog>

		<div class="flex min-w-0 flex-1 flex-col {viewFrame.current ? 'overflow-y-auto' : ''}">
			<Topbar menuOpen={mobileNav} onmenu={() => (mobileNav = !mobileNav)} />
			{#if meCloud()}
				<!-- On a phone the sidebar is closed: tenant and plan under the top bar. -->
				<div
					class="flex items-center gap-2 bg-nav-raised px-3.5 py-2 text-[12.5px] text-nav-ink md:hidden"
				>
					<TenantBadge
						id={meTenant()?.activeId ?? ''}
						name={meTenant()?.activeName ?? ''}
						size="sm"
					/>
					<span class="min-w-0 flex-1 truncate">{meTenant()?.activeName}</span>
					<span class="text-nav-muted">
						{m.cloud_switch_kind({ plan: planShort(meCloud()?.plan ?? '') })}
					</span>
				</div>
			{/if}
			<!-- The page lays itself out by the width of <main> (a size container, see
			     app.css), so next to the dock it behaves like a narrower window. -->
			<div class="flex min-w-0 flex-1 flex-col {docked ? 'pr-[var(--dock-w,440px)]' : ''}">
				<main
					id="main"
					class="@container mx-auto w-full max-w-[1600px] flex-1 p-4 sm:p-6 lg:px-8 lg:pt-7 lg:pb-8"
					tabindex="-1"
				>
					{#if session.passwordChangeRequired}
						<div class="mb-6">
							<Notice kind="warning" title={m.email_pw_required_title()}>
								{m.email_pw_required_text()}
								{#if !page.url.pathname.startsWith('/settings/security')}
									<a href="/settings/security" class="font-semibold text-brand-blue underline">
										{m.mfa_setup_required_link()}
									</a>
								{/if}
							</Notice>
						</div>
					{/if}
					{#if session.mfaSetupRequired}
						<div class="mb-6">
							<Notice kind="warning" title={m.mfa_setup_required_title()}>
								{m.mfa_setup_required_text()}
								{#if !page.url.pathname.startsWith('/settings/security')}
									<a href="/settings/security" class="font-semibold text-brand-blue underline">
										{m.mfa_setup_required_link()}
									</a>
								{/if}
							</Notice>
						</div>
					{/if}
					<ViewAsBanner />
					<!-- The operator's own banners stay out of a borrowed view (0.6.0). -->
					{#if !session.view}
						<AssistantWorkingBanner />
						<AssistantOffBanner />
						<LicenseBanner />
						<CloudBanner />
						<EmailMissingBanner />
						<EmailLoginNotice />
					{/if}
					<!-- The sidebar's host switcher restarts host-bound pages with the new host. -->
					{#key environmentSelection.version}
						{@render children()}
					{/key}
				</main>
			</div>
		</div>
	</div>
</div>

<ViewAsShell />
<StepUpDialog />
<HelpPanel />
<PlanLimitDialog />
<AssistantDock />
