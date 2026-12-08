<script lang="ts">
	import {
		EllipsisVertical,
		FileText,
		Pause,
		Play,
		RotateCw,
		Square,
		Trash2,
		Zap
	} from '@lucide/svelte';
	import Menu, { type MenuEntry } from './Menu.svelte';
	import type { ContainerAction, ContainerSummary } from '#lib/api/client.ts';
	import { actionApplies, actionLabel, actionPermission } from '#lib/containers.ts';
	import { session } from '#lib/session.svelte.ts';
	import { m } from '#lib/i18n.ts';

	let {
		envId,
		container,
		onaction,
		onremove,
		showDetailLinks = true
	}: {
		envId: string;
		container: ContainerSummary;
		onaction: (action: ContainerAction) => void;
		onremove: () => void;
		showDetailLinks?: boolean;
	} = $props();

	const icons = {
		start: Play,
		stop: Square,
		restart: RotateCw,
		pause: Pause,
		unpause: Play,
		kill: Zap
	};

	const items = $derived.by(() => {
		const list: MenuEntry[] = [];
		const base = `/containers/${encodeURIComponent(envId)}/${encodeURIComponent(container.id)}`;
		if (showDetailLinks) {
			list.push({ label: m.container_open_details(), href: base });
			if (session.can('container:logs')) {
				list.push({ label: m.container_open_logs(), icon: FileText, href: `${base}?tab=logs` });
			}
		}
		const actions = (['start', 'restart', 'stop', 'pause', 'unpause', 'kill'] as const).filter(
			(a) => session.can(actionPermission[a]) && actionApplies(a, container)
		);
		if (actions.length && list.length) list.push('separator');
		for (const a of actions) {
			list.push({ label: actionLabel(a), icon: icons[a], onselect: () => onaction(a) });
		}
		if (session.can('container:remove')) {
			list.push('separator');
			list.push({
				label: m.action_remove_ellipsis(),
				icon: Trash2,
				danger: true,
				disabled: container.protected,
				hint: container.protected ? m.container_protected_short() : undefined,
				onselect: onremove
			});
		}
		return list;
	});
</script>

{#if items.length}
	<Menu label={m.container_actions_for({ name: container.name })} {items}>
		{#snippet trigger()}
			<EllipsisVertical class="size-[18px]" aria-hidden="true" />
		{/snippet}
	</Menu>
{/if}
