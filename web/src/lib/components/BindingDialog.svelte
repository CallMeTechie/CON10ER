<script lang="ts">
	import { userLabel } from '#lib/users.ts';
	import Modal from './Modal.svelte';
	import Notice from './Notice.svelte';
	import RoleSelect from './RoleSelect.svelte';
	import {
		api,
		call,
		errorMessage,
		type Environment,
		type Group,
		type SubjectType,
		type User
	} from '#lib/api/client.ts';
	import { roles } from '#lib/roles.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m, roleLabel } from '#lib/i18n.ts';
	import { onOpen } from '#lib/dialog-open.svelte.ts';

	let {
		open = $bindable(false),
		subject,
		users = [],
		groups = [],
		environments,
		ondone
	}: {
		open?: boolean;
		/** Fixed subject; undefined lets the user choose one. */
		subject?: { type: SubjectType; id: string; name: string };
		users?: User[];
		groups?: Group[];
		environments: Environment[];
		ondone: () => void;
	} = $props();

	let subjectType = $state<SubjectType>('user');
	let subjectId = $state('');
	let role = $state('viewer');
	let scope = $state('');
	let busy = $state(false);
	let failure = $state('');
	const id = $props.id();

	const choices = $derived(
		subjectType === 'group'
			? groups.map((g) => ({ id: g.id, label: g.name }))
			: users.map((u) => ({
					id: u.id,
					label:
						u.kind === 'service' ? m.binding_service_option({ name: u.username }) : userLabel(u)
				}))
	);
	const roleDef = $derived(roles.list?.find((r) => r.name === role));
	const envOnlyRole = $derived(roleDef?.permissions.includes('host:shell') ?? false);

	onOpen(
		() => open,
		() => {
			subjectType = subject?.type ?? (users.length ? 'user' : 'group');
			subjectId = subject?.id ?? '';
			role = 'viewer';
			scope = '';
			failure = '';
		}
	);

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		const sid = subject?.id ?? subjectId;
		if (!sid) return;
		busy = true;
		failure = '';
		try {
			await call(
				api.POST('/role-bindings', {
					body: {
						subjectType: subject?.type ?? subjectType,
						subjectId: sid,
						role,
						environmentId: scope || undefined
					}
				})
			);
			toasts.success(m.binding_created({ role: roleLabel(role) }));
			open = false;
			ondone();
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}
</script>

<Modal
	bind:open
	title={subject ? m.binding_add_for({ name: subject.name }) : m.binding_add_title()}
	description={m.binding_add_description()}
	size="md"
>
	<form id="{id}-form" class="flex flex-col gap-4" onsubmit={submit}>
		{#if failure}<Notice kind="error">{failure}</Notice>{/if}
		{#if !subject}
			<fieldset class="flex flex-wrap gap-4 text-sm">
				<legend class="mb-2 font-medium">{m.binding_subject_type()}</legend>
				<label class="flex items-center gap-2">
					<input
						type="radio"
						class="size-4 accent-brand-blue"
						bind:group={subjectType}
						value="user"
						disabled={!users.length}
						onchange={() => (subjectId = '')}
					/>
					{m.binding_subject_user_or_service()}
				</label>
				<label class="flex items-center gap-2">
					<input
						type="radio"
						class="size-4 accent-brand-blue"
						bind:group={subjectType}
						value="group"
						disabled={!groups.length}
						onchange={() => (subjectId = '')}
					/>
					{m.binding_subject_group()}
				</label>
			</fieldset>
			<div class="flex flex-col gap-1.5">
				<label for="{id}-subject" class="text-sm font-medium">
					{subjectType === 'group' ? m.binding_subject_group() : m.binding_subject_user()}
				</label>
				<select id="{id}-subject" class="input" bind:value={subjectId} required>
					<option value="" disabled>{m.binding_choose()}</option>
					{#each choices as c (c.id)}
						<option value={c.id}>{c.label}</option>
					{/each}
				</select>
			</div>
		{/if}
		<RoleSelect bind:value={role} environmentScoped={!!scope} />
		<div class="flex flex-col gap-1.5">
			<label for="{id}-scope" class="text-sm font-medium">{m.binding_col_scope()}</label>
			<select id="{id}-scope" class="input" bind:value={scope} aria-describedby="{id}-scope-hint">
				<option value="">{m.binding_scope_global_option()}</option>
				{#each environments as env (env.id)}
					<option value={env.id}>{m.binding_scope_env_option({ name: env.name })}</option>
				{/each}
			</select>
			<p id="{id}-scope-hint" class="text-xs text-ink-faint">{m.binding_scope_hint()}</p>
		</div>
		{#if envOnlyRole && !scope}
			<Notice kind="warning">{m.binding_env_only_role()}</Notice>
		{/if}
	</form>
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>
			{m.common_cancel()}
		</button>
		<button
			type="submit"
			form="{id}-form"
			class="btn btn-primary"
			disabled={busy || !(subject?.id ?? subjectId) || (envOnlyRole && !scope)}
		>
			{m.binding_add()}
		</button>
	{/snippet}
</Modal>
