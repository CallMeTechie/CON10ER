<script lang="ts">
	import { pickable } from '#lib/cloudenv.ts';
	import { Plus, Trash2 } from '@lucide/svelte';
	import Modal from './Modal.svelte';
	import Notice from './Notice.svelte';
	import Spinner from './Spinner.svelte';
	import {
		api,
		call,
		errorMessage,
		type Environment,
		type Group,
		type GroupMappingInput,
		type IdentityProvider
	} from '#lib/api/client.ts';
	import { serverIdps, tenantIdps } from '#lib/idp.ts';
	import { roles } from '#lib/roles.svelte.ts';
	import { toasts } from '#lib/toast.svelte.ts';
	import { m, roleLabel } from '#lib/i18n.ts';
	import { onOpen } from '#lib/dialog-open.svelte.ts';

	let {
		open = $bindable(false),
		provider,
		tenant = false
	}: {
		open?: boolean;
		provider?: IdentityProvider;
		/** A provider of the active cloud tenant instead of one of the server. */
		tenant?: boolean;
	} = $props();

	const uid = $props.id();
	const idps = $derived(tenant ? tenantIdps : serverIdps);

	type Row = {
		key: number;
		externalGroup: string;
		ignoreCase: boolean;
		role: string;
		environmentId: string;
		localGroupId: string;
	};

	let rows = $state<Row[] | undefined>();
	let envs = $state<Environment[]>([]);
	let groups = $state<Group[]>([]);
	let busy = $state(false);
	let failure = $state('');
	let nextKey = 0;

	async function load(p: IdentityProvider) {
		try {
			const [list, e, g] = await Promise.all([
				idps.mappings(p.id),
				call(api.GET('/environments')).catch(() => [] as Environment[]),
				call(api.GET('/groups')).catch(() => [] as Group[]),
				roles.load().catch(() => undefined)
			]);
			envs = pickable(e);
			groups = g;
			rows = list.map((x) => ({
				key: nextKey++,
				externalGroup: x.externalGroup,
				ignoreCase: x.ignoreCase,
				role: x.role ?? '',
				environmentId: x.environmentId ?? '',
				localGroupId: x.localGroupId ?? ''
			}));
		} catch (err) {
			failure = errorMessage(err);
			rows = [];
		}
	}

	onOpen(
		() => open && !!provider,
		() => {
			const p = provider;
			if (!p) return;
			rows = undefined;
			failure = '';
			void load(p);
		}
	);

	function add() {
		rows = [
			...(rows ?? []),
			{
				key: nextKey++,
				externalGroup: '',
				ignoreCase: true,
				role: '',
				environmentId: '',
				localGroupId: ''
			}
		];
	}

	function remove(key: number) {
		rows = rows?.filter((r) => r.key !== key);
	}

	function rowError(r: Row): string | undefined {
		if (!r.externalGroup.trim()) return m.idp_mapping_group_required();
		if (!r.role && !r.localGroupId) return m.idp_mapping_target_required();
		if (r.environmentId && !r.role) return m.idp_mapping_env_needs_role();
		return undefined;
	}

	const ready = $derived(!!rows && rows.every((r) => !rowError(r)) && !busy);

	async function save(e: SubmitEvent) {
		e.preventDefault();
		if (!provider || !rows || !ready) return;
		busy = true;
		failure = '';
		const mappings: GroupMappingInput[] = rows.map((r) => ({
			externalGroup: r.externalGroup.trim(),
			ignoreCase: r.ignoreCase,
			role: r.role || undefined,
			environmentId: r.environmentId || undefined,
			localGroupId: r.localGroupId || undefined
		}));
		try {
			await idps.setMappings(provider.id, mappings);
			toasts.success(m.idp_mappings_saved({ name: provider.name }));
			open = false;
		} catch (err) {
			failure = errorMessage(err);
		} finally {
			busy = false;
		}
	}
</script>

<Modal
	bind:open
	title={m.idp_mappings_title({ name: provider?.name ?? '' })}
	description={m.idp_mappings_intro()}
	size="xl"
>
	<form id="{uid}-form" class="flex flex-col gap-4" onsubmit={save} novalidate>
		{#if failure}<Notice kind="error">{failure}</Notice>{/if}
		{#if !rows}
			<Spinner label={m.common_loading()} />
		{:else}
			{#each rows as r, i (r.key)}
				{@const err = rowError(r)}
				<fieldset class="flex flex-col gap-3 rounded-lg border border-line p-3">
					<legend class="sr-only">{m.idp_mapping_legend({ n: i + 1 })}</legend>
					<div class="grid gap-3 sm:grid-cols-[2fr_1fr_1fr_1fr_auto] sm:items-end">
						<div class="flex flex-col gap-1.5">
							<label for="{uid}-{r.key}-group" class="text-sm font-medium">
								{m.idp_mapping_external()}
							</label>
							<input
								id="{uid}-{r.key}-group"
								class="input font-mono text-xs"
								bind:value={r.externalGroup}
								placeholder="con10er-admins"
								spellcheck={false}
								aria-invalid={err && !r.externalGroup.trim() ? 'true' : undefined}
							/>
						</div>
						<div class="flex flex-col gap-1.5">
							<label for="{uid}-{r.key}-role" class="text-sm font-medium">
								{m.field_role()}
							</label>
							<select id="{uid}-{r.key}-role" class="input" bind:value={r.role}>
								<option value="">{m.idp_mapping_no_role()}</option>
								{#each roles.list ?? [] as role (role.name)}
									<option value={role.name}>{roleLabel(role.name)}</option>
								{/each}
							</select>
						</div>
						<div class="flex flex-col gap-1.5">
							<label for="{uid}-{r.key}-env" class="text-sm font-medium">
								{m.binding_col_scope()}
							</label>
							<select
								id="{uid}-{r.key}-env"
								class="input"
								bind:value={r.environmentId}
								disabled={!r.role}
							>
								<option value="">{tenant ? m.csso_whole() : m.binding_scope_global()}</option>
								{#each envs as env (env.id)}
									<option value={env.id}>{env.name}</option>
								{/each}
							</select>
						</div>
						<div class="flex flex-col gap-1.5">
							<label for="{uid}-{r.key}-local" class="text-sm font-medium">
								{m.idp_mapping_local_group()}
							</label>
							<select id="{uid}-{r.key}-local" class="input" bind:value={r.localGroupId}>
								<option value="">{m.idp_mapping_no_group()}</option>
								{#each groups as g (g.id)}
									<option value={g.id}>{g.name}</option>
								{/each}
							</select>
						</div>
						<button
							type="button"
							class="btn-ghost inline-grid size-9 place-items-center rounded-md text-danger-ink"
							aria-label={m.idp_mapping_remove({ n: i + 1 })}
							onclick={() => remove(r.key)}
						>
							<Trash2 class="size-4" aria-hidden="true" />
						</button>
					</div>
					<label class="flex items-center gap-2 text-sm">
						<input type="checkbox" bind:checked={r.ignoreCase} />
						{m.idp_mapping_ignore_case()}
					</label>
					{#if err}<p class="text-xs text-danger-ink">{err}</p>{/if}
				</fieldset>
			{:else}
				<p class="rounded-lg border border-line px-4 py-6 text-center text-sm text-ink-muted">
					{m.idp_mappings_empty()}
				</p>
			{/each}
			<div>
				<button type="button" class="btn btn-secondary btn-sm" onclick={add}>
					<Plus class="size-4" aria-hidden="true" />{m.idp_mapping_add()}
				</button>
			</div>
			<p class="text-xs text-ink-faint">{m.idp_mappings_pattern_hint()}</p>
		{/if}
	</form>
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>
			{m.common_cancel()}
		</button>
		<button type="submit" form="{uid}-form" class="btn btn-primary" disabled={!ready}>
			{busy ? m.idp_saving() : m.common_save()}
		</button>
	{/snippet}
</Modal>
