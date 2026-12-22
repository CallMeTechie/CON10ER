/** Helpers for sign-in through identity providers (OIDC, LDAP/Active Directory). */
import {
	api,
	call,
	type GroupMapping,
	type GroupMappingInput,
	type IdentityProvider,
	type IdentityProviderKind,
	type IdentityProviderRequest,
	type IdentityProviderTestResult,
	type LdapConfig
} from '#lib/api/client.ts';
import { m } from '#lib/i18n.ts';

/** Text for the `error` code the server appends to /login after a failed OIDC sign-in. */
export function idpLoginError(code: string): string {
	switch (code) {
		case 'idp_unavailable':
			return m.idp_error_unavailable();
		case 'state_invalid':
			return m.idp_error_state();
		case 'not_linked':
			return m.idp_error_not_linked();
		case 'username_taken':
			return m.idp_error_username_taken();
		case 'group_denied':
			return m.idp_error_group_denied();
		case 'license_required':
			return m.idp_error_license_required();
		case 'plan_feature':
			return m.cloud_idp_plan_feature();
		case 'plan_limit':
			return m.cloud_idp_plan_limit();
		case 'tenant_suspended':
			return m.cloud_idp_suspended();
		case 'sso_unavailable':
			return m.csso_err_unavailable();
		case 'email_missing':
			return m.csso_err_email_missing();
		case 'email_taken':
			return m.csso_err_email_taken();
		case 'tenant_read_only':
			return m.csso_err_read_only();
		case 'platform_account':
			return m.csso_err_platform();
		case 'account_disabled':
			return m.idp_error_account_disabled();
		case 'account_locked':
			return m.idp_error_account_locked();
		case 'rate_limited':
			return m.idp_error_rate_limited();
		default:
			return m.idp_error_failed();
	}
}

export function idpKindLabel(kind: IdentityProviderKind): string {
	return kind === 'oidc' ? m.idp_kind_oidc() : m.idp_kind_ldap();
}

/** What went wrong in the connection test of a cloud tenant's provider. */
export function idpTestProblem(r: IdentityProviderTestResult): string {
	switch (r.problem) {
		case 'unreachable':
			return m.csso_test_unreachable();
		case 'certificate':
			return m.csso_test_certificate();
		case 'issuer':
			return m.csso_test_issuer();
		case 'too_large':
			return m.csso_test_too_large();
		case 'invalid':
			return m.csso_test_invalid();
		default:
			return r.error ?? '';
	}
}

/** The requests of the provider dialogs: for the whole server or for the active cloud tenant. */
export interface IdpApi {
	create(body: IdentityProviderRequest): Promise<IdentityProvider>;
	update(id: string, body: IdentityProviderRequest): Promise<IdentityProvider>;
	mappings(id: string): Promise<GroupMapping[]>;
	setMappings(id: string, mappings: GroupMappingInput[]): Promise<unknown>;
}

const path = (providerId: string) => ({ params: { path: { providerId } } });

export const serverIdps: IdpApi = {
	create: (body) => call(api.POST('/identity-providers', { body })),
	update: (id, body) => call(api.PUT('/identity-providers/{providerId}', { ...path(id), body })),
	mappings: (id) => call(api.GET('/identity-providers/{providerId}/group-mappings', path(id))),
	setMappings: (id, mappings) =>
		call(
			api.PUT('/identity-providers/{providerId}/group-mappings', {
				...path(id),
				body: { mappings }
			})
		)
};

export const tenantIdps: IdpApi = {
	create: (body) => call(api.POST('/cloud/workspace/sso', { body })),
	update: (id, body) => call(api.PUT('/cloud/workspace/sso/{providerId}', { ...path(id), body })),
	mappings: (id) => call(api.GET('/cloud/workspace/sso/{providerId}/group-mappings', path(id))),
	setMappings: (id, mappings) =>
		call(
			api.PUT('/cloud/workspace/sso/{providerId}/group-mappings', {
				...path(id),
				body: { mappings }
			})
		)
};

/** Assignments made by the group sync carry the source `external:<providerId>`. */
export function isExternalSource(source: string | undefined): boolean {
	return !!source && source.startsWith('external:');
}

/** Attribute and filter defaults for Microsoft Active Directory. */
export const ACTIVE_DIRECTORY_PRESET: Partial<LdapConfig> = {
	userFilter: '(&(objectClass=user)(sAMAccountName={username}))',
	usernameAttribute: 'sAMAccountName',
	emailAttribute: 'mail',
	nameAttribute: 'displayName',
	groupFilter: '(&(objectClass=group)(member={dn}))',
	groupNameAttribute: 'cn',
	useMemberOf: true
};
