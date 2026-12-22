/** Helpers for sign-in through identity providers (OIDC, LDAP/Active Directory). */
import type { IdentityProviderKind, LdapConfig } from '#lib/api/client.ts';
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
