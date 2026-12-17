<script lang="ts">
	import { MailCheck, Send } from '@lucide/svelte';
	import Notice from './Notice.svelte';
	import StatusChip from './StatusChip.svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import type { components } from '../api/schema';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';

	/** Which e-mail channel sends system mail (confirmation links, password reset, notices). */
	let { reload = 0 }: { reload?: number } = $props();

	let settings = $state<components['schemas']['SystemEmailSettings'] | undefined>();
	let choice = $state('');
	let failure = $state('');
	let busy = $state(false);

	async function load() {
		try {
			settings = await call(api.GET('/settings/system-email'));
			choice = settings.channelId ?? '';
			failure = '';
		} catch (err) {
			failure = errorMessage(err);
		}
	}

	$effect(() => {
		void reload;
		void load();
	});

	async function save() {
		busy = true;
		try {
			settings = await call(api.PUT('/settings/system-email', { body: { channelId: choice } }));
			toasts.success(m.prof_sys_saved());
		} catch (err) {
			toasts.error(m.prof_save_failed(), errorMessage(err));
		} finally {
			busy = false;
		}
	}

	async function test() {
		busy = true;
		try {
			await call(api.POST('/settings/system-email/test'));
			toasts.success(m.prof_sys_test_sent());
		} catch (err) {
			toasts.error(m.prof_sys_test_failed(), errorMessage(err));
		} finally {
			busy = false;
		}
	}
</script>

<section class="card p-5" aria-labelledby="sys-mail">
	<div class="flex flex-wrap items-start justify-between gap-3">
		<div class="min-w-0">
			<h2 id="sys-mail" class="flex items-center gap-2 font-display text-base font-semibold">
				<MailCheck class="size-4 text-ink-faint" aria-hidden="true" />{m.prof_sys_title()}
			</h2>
			<p class="mt-1 max-w-3xl text-sm text-ink-muted">{m.prof_sys_hint()}</p>
		</div>
		{#if settings}
			<StatusChip
				tone={settings.configured ? 'ok' : 'warn'}
				label={settings.configured ? m.prof_sys_on() : m.prof_sys_off()}
			/>
		{/if}
	</div>
	{#if failure}
		<div class="mt-3"><Notice kind="error">{failure}</Notice></div>
	{:else if settings}
		{#if settings.channels.length === 0}
			<div class="mt-3"><Notice kind="info">{m.prof_sys_no_channels()}</Notice></div>
		{:else}
			<div class="mt-4 flex flex-wrap items-end gap-3">
				<div class="flex min-w-64 flex-col gap-1.5">
					<label for="sys-mail-channel" class="text-sm font-medium">{m.prof_sys_channel()}</label>
					<select id="sys-mail-channel" class="input" bind:value={choice}>
						<option value="">{m.prof_sys_none()}</option>
						{#each settings.channels as c (c.id)}
							<option value={c.id}>
								{c.name} · {c.sender}{c.enabled ? '' : ` (${m.prof_sys_channel_off()})`}
							</option>
						{/each}
					</select>
				</div>
				<button
					type="button"
					class="btn btn-primary"
					disabled={busy || choice === (settings.channelId ?? '')}
					onclick={save}
				>
					{m.common_save()}
				</button>
				{#if settings.configured}
					<button type="button" class="btn btn-secondary" disabled={busy} onclick={test}>
						<Send class="size-4" aria-hidden="true" />{m.prof_sys_test()}
					</button>
				{/if}
			</div>
			{#if settings.channelId && !settings.configured}
				<div class="mt-3"><Notice kind="warning">{m.prof_sys_channel_unusable()}</Notice></div>
			{/if}
		{/if}
	{/if}
</section>
