<script lang="ts">
	import { userLabel } from '#lib/users.ts';
	import { Bot, User as UserIcon, UserMinus, UserPlus } from '@lucide/svelte';
	import Modal from './Modal.svelte';
	import Notice from './Notice.svelte';
	import StatusChip from './StatusChip.svelte';
	import { api, call, errorMessage, type Group, type User } from '#lib/api/client.ts';
	import { isExternalSource } from '#lib/idp.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { formatDateTime, formatRelative, m } from '#lib/i18n.ts';
	import { onOpen } from '#lib/dialog-open.svelte.ts';

	let {
		open = $bindable(false),
		group,
		candidates,
		onchange
	}: {
		open?: boolean;
		group?: Group;
		/** Users and service accounts that can be added. */
		candidates: User[];
		onchange: (g: Group) => void;
	} = $props();

	let current = $state<Group | undefined>();
	let adding = $state('');
	let busy = $state(false);
	let failure = $state('');
	const id = $props.id();

	onOpen(
		() => open,
		() => {
			current = group;
			adding = '';
			failure = '';
		}
	);

	const memberIds = $derived(new Set(current?.members.map((x) => x.userId) ?? []));
	const addable = $derived(candidates.filter((u) => !memberIds.has(u.id)));

	async function add(e: SubmitEvent) {
		e.preventDefault();
		const g = current;
		if (!g || !adding) return;
		busy = true;
		failure = '';
		try {
			const updated = await call(
				api.PUT('/groups/{groupId}/members/{userId}', {
					params: { path: { groupId: g.id, userId: adding } }
				})
			);
			const found = candidates.find((u) => u.id === adding);
			const name = found ? userLabel(found) : '';
			current = updated;
			adding = '';
			toasts.success(m.group_member_added({ name, group: g.name }));
			onchange(updated);
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}

	async function remove(userId: string, name: string) {
		const g = current;
		if (!g) return;
		busy = true;
		failure = '';
		try {
			await call(
				api.DELETE('/groups/{groupId}/members/{userId}', {
					params: { path: { groupId: g.id, userId } }
				})
			);
			current = { ...g, members: g.members.filter((x) => x.userId !== userId) };
			toasts.success(m.group_member_removed({ name, group: g.name }));
			onchange(current);
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}
</script>

<Modal bind:open title={m.group_members_title({ name: current?.name ?? '' })} size="md">
	<div class="flex flex-col gap-4">
		{#if failure}<Notice kind="error">{failure}</Notice>{/if}
		<form class="flex flex-wrap items-end gap-2" onsubmit={add}>
			<div class="flex min-w-56 flex-1 flex-col gap-1.5">
				<label for="{id}-add" class="text-sm font-medium">{m.group_member_add_label()}</label>
				<select id="{id}-add" class="input" bind:value={adding} disabled={!addable.length}>
					<option value="" disabled>
						{addable.length ? m.binding_choose() : m.group_no_candidates()}
					</option>
					{#each addable as u (u.id)}
						<option value={u.id}>
							{u.kind === 'service' ? m.binding_service_option({ name: u.username }) : userLabel(u)}
						</option>
					{/each}
				</select>
			</div>
			<button type="submit" class="btn btn-primary" disabled={busy || !adding}>
				<UserPlus class="size-4" aria-hidden="true" />{m.group_member_add()}
			</button>
		</form>
		<ul
			class="divide-y divide-line-soft rounded-lg border border-line"
			aria-label={m.group_members()}
		>
			{#each current?.members ?? [] as mem (mem.userId)}
				<li class="flex items-center gap-3 px-4 py-2.5 text-sm">
					{#if mem.kind === 'service'}
						<Bot class="size-4 text-ink-faint" aria-hidden="true" />
						<span class="sr-only">{m.binding_subject_service()}:</span>
					{:else}
						<UserIcon class="size-4 text-ink-faint" aria-hidden="true" />
					{/if}
					<span class="min-w-0 flex-1">
						<span class="font-medium">{mem.username}</span>
						{#if isExternalSource(mem.source)}
							<StatusChip small tone="info" label={m.idp_badge_synced()} />
						{/if}
						{#if mem.displayName && mem.displayName !== mem.username}
							<span class="text-ink-muted">· {mem.displayName}</span>
						{/if}
						<span class="block text-xs text-ink-faint" title={formatDateTime(mem.addedAt)}>
							{m.group_member_since({ when: formatRelative(mem.addedAt) })}
						</span>
					</span>
					<button
						type="button"
						class="btn-ghost inline-grid size-8 place-items-center rounded-md text-danger-ink"
						aria-label={m.group_member_remove_label({ name: mem.username })}
						disabled={busy}
						onclick={() => remove(mem.userId, mem.username)}
					>
						<UserMinus class="size-4" aria-hidden="true" />
					</button>
				</li>
			{:else}
				<li class="px-4 py-6 text-center text-sm text-ink-muted">{m.group_no_members()}</li>
			{/each}
		</ul>
	</div>
	{#snippet footer()}
		<button type="button" class="btn btn-primary" onclick={() => (open = false)}>
			{m.common_done()}
		</button>
	{/snippet}
</Modal>
