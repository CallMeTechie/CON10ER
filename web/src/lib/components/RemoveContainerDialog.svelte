<script lang="ts">
	import ConfirmDialog from './ConfirmDialog.svelte';
	import { removeContainer } from '#lib/container-ops.ts';
	import { m } from '#lib/i18n.ts';
	import { onOpen } from '#lib/dialog-open.svelte.ts';

	let {
		open = $bindable(false),
		envId,
		container,
		onremoved
	}: {
		open?: boolean;
		envId: string;
		container: { id: string; name: string; state: string } | undefined;
		onremoved?: () => void;
	} = $props();

	let force = $state(false);
	let volumes = $state(false);
	let busy = $state(false);

	// Fresh options each time the dialog opens.
	onOpen(
		() => open,
		() => {
			force = container?.state === 'running';
			volumes = false;
		}
	);

	async function confirm() {
		if (!container) return;
		busy = true;
		const ok = await removeContainer(envId, container, { force, volumes });
		busy = false;
		if (ok) {
			open = false;
			onremoved?.();
		}
	}
</script>

<ConfirmDialog
	bind:open
	title={m.remove_title({ name: container?.name ?? '' })}
	description={m.remove_description()}
	confirmLabel={m.action_remove()}
	danger
	{busy}
	onconfirm={confirm}
>
	<fieldset class="flex flex-col gap-3">
		<legend class="sr-only">{m.remove_options()}</legend>
		<label class="flex items-start gap-3 text-sm">
			<input type="checkbox" class="mt-0.5 size-4 accent-brand-blue" bind:checked={force} />
			<span>
				<span class="font-medium">{m.remove_force()}</span>
				<span class="block text-ink-muted">{m.remove_force_hint()}</span>
			</span>
		</label>
		<label class="flex items-start gap-3 text-sm">
			<input type="checkbox" class="mt-0.5 size-4 accent-brand-blue" bind:checked={volumes} />
			<span>
				<span class="font-medium">{m.remove_volumes()}</span>
				<span class="block text-ink-muted">{m.remove_volumes_hint()}</span>
			</span>
		</label>
	</fieldset>
</ConfirmDialog>
