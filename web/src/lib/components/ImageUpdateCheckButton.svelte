<script lang="ts">
	import { RefreshCw } from '@lucide/svelte';
	import { api, call, errorMessage } from '#lib/api/client.ts';
	import { waitForJob } from '#lib/jobs.ts';
	import { session } from '#lib/session.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m } from '#lib/i18n.ts';

	/**
	 * Starts an image update check (a job) for a host or one stack, waits for it and then
	 * calls `onchecked` so the page can reload the results.
	 */
	let {
		envId,
		stackId,
		disabled = false,
		small = false,
		onchecked
	}: {
		envId: string;
		stackId?: string;
		disabled?: boolean;
		small?: boolean;
		onchecked: () => void;
	} = $props();

	let running = $state(false);
	const allowed = $derived(
		!!envId && session.canEnv('job:manage', envId) && session.canEnv('image:read', envId)
	);

	// Stop polling when the component goes away.
	const controller = new AbortController();
	$effect(() => () => controller.abort());

	async function check() {
		running = true;
		try {
			const job = await call(
				api.POST('/environments/{envId}/image-updates/check', {
					params: { path: { envId } },
					body: stackId ? { stackId } : {}
				})
			);
			const done = await waitForJob(job.id, { signal: controller.signal });
			if (controller.signal.aborted) return;
			if (done.status === 'succeeded') toasts.success(m.imgupd_check_done());
			else toasts.error(m.imgupd_check_failed(), done.error);
			onchecked();
		} catch (err) {
			if (!controller.signal.aborted) toasts.error(m.imgupd_check_failed(), errorMessage(err));
		} finally {
			running = false;
		}
	}
</script>

{#if allowed}
	<button
		type="button"
		class="btn btn-secondary {small ? 'btn-sm' : ''}"
		disabled={disabled || running}
		aria-busy={running}
		onclick={check}
	>
		<RefreshCw
			class="{small ? 'size-3.5' : 'size-4'} {running ? 'animate-spin' : ''}"
			aria-hidden="true"
		/>
		{running ? m.imgupd_checking() : m.imgupd_check()}
	</button>
{/if}
