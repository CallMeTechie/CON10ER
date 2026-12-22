<script lang="ts">
	import { Check, Users } from '@lucide/svelte';
	import CreateStackDialog from '../CreateStackDialog.svelte';
	import Notice from '../Notice.svelte';
	import Spinner from '../Spinner.svelte';
	import CloudAppForm from './CloudAppForm.svelte';
	import PlanCard from './PlanCard.svelte';
	import StartAppCard from './StartAppCard.svelte';
	import { api, call, errorMessage, type Environment } from '#lib/api/client.ts';
	import type { AppSummary } from '#lib/apps.ts';
	import { mayStart, type CloudWorkspace } from '#lib/cloud.svelte.ts';
	import { startApps } from '#lib/cloudapps.ts';
	import { CLOUD_ID } from '#lib/cloudenv.ts';
	import { m } from '#lib/i18n.ts';
	import { session } from '#lib/session.svelte.ts';
	import { SETTINGS } from '#lib/settings-nav.ts';
	import { shellData } from '#lib/shell.svelte.ts';

	/** Start page of a workspace without a stack: choose an app, start it. */
	let { ws }: { ws: CloudWorkspace } = $props();

	let apps = $state<AppSummary[] | undefined>();
	let failure = $state('');
	let chosen = $state('');
	let form = $state<HTMLElement | undefined>();
	let createOpen = $state(false);
	let createTab = $state<string | undefined>();

	$effect(() => {
		call(api.GET('/apps'))
			.then((l) => {
				apps = startApps(l.apps);
				chosen ||= apps[0]?.id ?? '';
			})
			.catch((err) => (failure = errorMessage(err)));
	});

	const app = $derived(apps?.find((a) => a.id === chosen));
	const environments = $derived<Environment[]>(shellData.environments ?? []);
	/** "Lena Vogt" → "Lena"; addresses and single words stay as they are. */
	const firstName = (n: string) => (n.includes('@') ? n : (n.trim().split(/\s+/)[0] ?? n));
	const name = $derived(firstName(session.user?.displayName || session.user?.username || ''));
	const canStart = $derived(mayStart());
	const freeUsers = $derived(Math.max(0, ws.limits.users - ws.usage.users));

	/** On a phone the form opens with the first tap. */
	let picked = $state(false);
	function pick(a: AppSummary) {
		picked = true;
		chosen = a.id;
		requestAnimationFrame(() => {
			const reduce = matchMedia('(prefers-reduced-motion: reduce)').matches;
			form?.scrollIntoView({ block: 'nearest', behavior: reduce ? 'auto' : 'smooth' });
			form?.focus({ preventScroll: true });
		});
	}

	function create(tab?: string) {
		createTab = tab;
		createOpen = true;
	}
</script>

<div class="flex flex-col gap-5">
	<div class="flex flex-wrap items-end justify-between gap-3">
		<div class="min-w-0">
			<h1 class="font-display text-2xl leading-tight font-bold sm:text-[28px]">
				{m.cloud_welcome_title({ name })}
			</h1>
			<p class="mt-1 text-sm text-ink-muted">
				{canStart ? m.cloud_welcome_text() : m.cloud_welcome_view()}
			</p>
		</div>
		{#if canStart}
			<span
				class="inline-flex items-center gap-1.5 rounded-full bg-chip-ok px-3 py-1 text-[11px] font-bold tracking-wide text-success-ink uppercase max-sm:hidden"
			>
				<Check class="size-3.5" aria-hidden="true" />{m.cloud_ready()}
			</span>
		{/if}
	</div>

	{#if failure}<Notice kind="error" title={m.app_load_failed()}>{failure}</Notice>{/if}

	<div class="grid items-start gap-5 @main-xl:grid-cols-[minmax(0,1fr)_290px]">
		<div class="flex min-w-0 flex-col gap-4">
			{#if !apps && !failure}
				<div class="card p-6"><Spinner label={m.common_loading()} /></div>
			{:else if apps && canStart}
				<div class="hidden gap-3 sm:grid sm:grid-cols-2 @main-lg:grid-cols-3">
					{#each apps as a (a.id)}
						<StartAppCard app={a} selected={a.id === chosen} onstart={() => pick(a)} />
					{/each}
				</div>
				<div class="card px-4 py-1 sm:hidden">
					{#each apps as a (a.id)}
						<StartAppCard app={a} row primary={a.id === chosen} onstart={() => pick(a)} />
					{/each}
				</div>
				<a href="/apps" class="btn btn-secondary justify-center text-ink sm:hidden">
					{m.cloud_all_apps()}
				</a>
				<div class="flex flex-wrap gap-x-5 gap-y-2 text-[13px] font-semibold text-brand-blue">
					<a href="/apps" class="hover:underline max-sm:hidden">{m.cloud_all_apps()}</a>
					<button type="button" class="hover:underline" onclick={() => create()}>
						{m.cloud_paste_compose()}
					</button>
					{#if session.can('git:manage')}
						<button type="button" class="hover:underline" onclick={() => create('git')}>
							{m.cloud_from_git()}
						</button>
					{/if}
				</div>
				{#if app}
					<div
						bind:this={form}
						tabindex="-1"
						class="scroll-my-4 outline-none {picked ? '' : 'max-sm:hidden'}"
					>
						<CloudAppForm {app} {ws} stacks={[]} {environments} look="start" />
					</div>
				{/if}
			{/if}
		</div>
		<div class="flex flex-col gap-4">
			<PlanCard {ws} look="start" />
			{#if session.can('user:manage')}
				<section class="card flex flex-col gap-2 p-[18px]">
					<h2 class="font-display text-[15px] font-bold">{m.cloud_team_title()}</h2>
					<p class="text-[13px] text-ink-muted">
						{ws.limits.users < 0
							? m.cloud_team_unlimited()
							: m.cloud_team_free({ free: freeUsers, limit: ws.limits.users })}
					</p>
					<a href={SETTINGS.users} class="btn btn-secondary btn-sm mt-1 justify-center text-ink">
						<Users class="size-3.5" aria-hidden="true" />{m.cloud_team_invite()}
					</a>
				</section>
			{/if}
		</div>
	</div>
</div>

<CreateStackDialog
	bind:open={createOpen}
	envId={CLOUD_ID}
	hostName={m.cloud_brand()}
	openTab={createTab}
/>
