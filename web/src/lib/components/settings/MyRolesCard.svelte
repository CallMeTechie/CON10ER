<script lang="ts">
	import LevelBadge from './LevelBadge.svelte';
	import { session } from '#lib/session.svelte.ts';
	import { isPlatformAdmin, meTenant } from '#lib/tenants.ts';
	import { m, roleLabel } from '#lib/i18n.ts';

	// "Deine Rollen" on Einstellungen › Persönlich › Profil (0.6.0): only an overview; roles are
	// given under Mandant › Benutzer & Rollen.
	const role = $derived(session.user?.role ?? '');
	const tenant = $derived(meTenant());

	function hint(r: string): string {
		switch (r) {
			case 'administrator':
				return m.role_administrator_hint();
			case 'operator':
				return m.role_operator_hint();
			case 'viewer':
				return m.role_viewer_hint();
			case 'auditor':
				return m.role_auditor_hint();
			case 'deployer':
				return m.role_deployer_hint();
			case 'assistant':
				return m.role_assistant_hint();
			default:
				return '';
		}
	}
	const where = $derived(
		tenant?.homeId && tenant.tenants?.length
			? m.ia06_roles_in_tenant({
					name: tenant.tenants.find((t) => t.id === tenant.homeId)?.name ?? tenant.activeName
				})
			: tenant?.activeId
				? m.ia06_roles_in_tenant({ name: tenant.activeName })
				: m.ia06_roles_everywhere()
	);
</script>

<section class="card overflow-hidden" aria-labelledby="my-roles">
	<div class="px-6 pt-5 pb-3">
		<h2 id="my-roles" class="font-display text-base font-semibold">{m.ia06_roles_title()}</h2>
		<p class="mt-1 text-sm text-ink-muted">{m.ia06_roles_hint()}</p>
	</div>
	<div class="overflow-x-auto">
		<table class="data-table min-w-[560px]">
			<thead>
				<tr>
					<th scope="col">{m.ia06_roles_col_role()}</th>
					<th scope="col">{m.ia06_roles_col_where()}</th>
					<th scope="col">{m.ia06_roles_col_what()}</th>
				</tr>
			</thead>
			<tbody>
				{#if isPlatformAdmin()}
					<tr>
						<td><LevelBadge level="server" text={m.ia06_role_operator()} /></td>
						<td>{m.ia06_roles_server()}</td>
						<td class="text-ink-faint">{m.ia06_role_operator_what()}</td>
					</tr>
				{/if}
				<tr>
					<td><LevelBadge level="tenant" text={roleLabel(role)} /></td>
					<td>{where}</td>
					<td class="text-ink-faint">{hint(role)}</td>
				</tr>
			</tbody>
		</table>
	</div>
</section>
