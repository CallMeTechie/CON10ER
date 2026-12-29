import createClient, { type Middleware } from 'openapi-fetch';
import { m } from '#lib/i18n.ts';
import type { components, paths } from './schema';

type Schemas = components['schemas'];
export type SystemInfo = Schemas['SystemInfo'];
export type Health = Schemas['Health'];
export type ApiError = Schemas['Error'];
export type AuthStatus = Schemas['AuthStatus'];
export type User = Schemas['User'];
export type Me = Schemas['Me'];
export type OAuthConsentRequest = Schemas['OAuthConsentRequest'];
export type OAuthApproveRequest = Schemas['OAuthApproveRequest'];
export type OAuthGrant = Schemas['OAuthGrant'];
export type AssistantModel = Schemas['AssistantModel'];
export type AssistantAccess = Schemas['AssistantAccess'];
export type AssistantProgram = Schemas['AssistantProgram'];
export type AssistantProgramAccess = Schemas['AssistantProgramAccess'];
export type AssistantProgramToken = Schemas['AssistantProgramToken'];
export type Role = Schemas['Role'];
export type Session = Schemas['Session'];
export type Environment = Schemas['Environment'];
export type Enrollment = Schemas['Enrollment'];
export type HostStats = Schemas['HostStats'];
export type TerminalSession = Schemas['TerminalSession'];
export type ContainerSummary = Schemas['ContainerSummary'];
export type ContainerDetail = Schemas['ContainerDetail'];
export type ContainerState = Schemas['ContainerState'];
export type ContainerHealth = Schemas['ContainerHealth'];
export type ContainerAction = Schemas['ContainerAction'];
export type ContainerUsage = Schemas['ContainerUsage'];
export type PortMapping = Schemas['PortMapping'];
export type AuditEvent = Schemas['AuditEvent'];
export type AuditPage = Schemas['AuditPage'];
export type AuditVerification = Schemas['AuditVerification'];
export type StackStatus = Schemas['StackStatus'];
export type StackSummary = Schemas['StackSummary'];
export type StackEntry = components['schemas']['StackEntry'];
export type StackDetail = Schemas['StackDetail'];
export type StackGroup = Schemas['StackGroup'];
export type StackGroupRef = Schemas['StackGroupRef'];
export type StackDraft = Schemas['StackDraft'];
export type StackService = Schemas['StackService'];
export type StackOperation = Schemas['StackOperation'];
export type StackRevision = Schemas['StackRevision'];
export type StackSecret = Schemas['StackSecret'];
export type StackAction = Schemas['StackAction'];
export type StackPlan = Schemas['StackPlan'];
export type ValidationResult = Schemas['ValidationResult'];
export type StackVariable = Schemas['StackVariable'];
export type ValidationIssue = Schemas['ValidationIssue'];
export type ImageSummary = Schemas['ImageSummary'];
export type NetworkSummary = Schemas['NetworkSummary'];
export type VolumeSummary = Schemas['VolumeSummary'];
export type PruneResult = Schemas['PruneResult'];
export type MfaStatus = Schemas['MfaStatus'];
export type MfaRequired = Schemas['MfaRequired'];
export type SecondFactorMethod = Schemas['SecondFactorMethod'];
export type TotpEnrollment = Schemas['TotpEnrollment'];
export type WebAuthnCredential = Schemas['WebAuthnCredential'];
export type PermissionInfo = Schemas['PermissionInfo'];
export type RoleDefinition = Schemas['RoleDefinition'];
export type Group = Schemas['Group'];
export type GroupMember = Schemas['GroupMember'];
export type RoleBinding = Schemas['RoleBinding'];
export type SubjectType = Schemas['SubjectType'];
export type ApiToken = Schemas['ApiToken'];
export type ApiTokenCreated = Schemas['ApiTokenCreated'];
export type CreateTokenRequest = Schemas['CreateTokenRequest'];
export type FileEntry = Schemas['FileEntry'];
export type FileListing = Schemas['FileListing'];
export type FileContent = Schemas['FileContent'];
export type LoginProvider = Schemas['LoginProvider'];
export type IdentityProvider = Schemas['IdentityProvider'];
export type IdentityProviderKind = Schemas['IdentityProviderKind'];
export type IdentityProviderRequest = Schemas['IdentityProviderRequest'];
export type IdentityProviderTestResult = Schemas['IdentityProviderTestResult'];
export type OidcConfig = Schemas['OidcConfig'];
export type LdapConfig = Schemas['LdapConfig'];
export type GroupMapping = Schemas['GroupMapping'];
export type GroupMappingInput = Schemas['GroupMappingInput'];
export type AuthSettings = Schemas['AuthSettings'];
export type UserIdentity = Schemas['UserIdentity'];
export type HostLabelSummary = Schemas['HostLabelSummary'];
export type ScanPolicy = Schemas['ScanPolicy'];
export type ScanPolicyInput = Schemas['ScanPolicyInput'];
export type ScanPolicyAction = Schemas['ScanPolicyAction'];
export type ScanException = Schemas['ScanException'];
export type ScanExceptionInput = Schemas['ScanExceptionInput'];
export type ScanCheck = Schemas['ScanCheck'];
export type ScanModuleKey = Schemas['ScanModuleKey'];
export type ScanModuleInfo = Schemas['ScanModuleInfo'];
export type ScanModuleStatus = Schemas['ScanModuleStatus'];
export type ScanModuleQuote = Schemas['ScanModuleQuote'];
export type KubernetesRule = Schemas['KubernetesRule'];
export type ExternalScanStatus = Schemas['ExternalScanStatus'];
export type ExternalDomain = Schemas['ExternalDomain'];
export type ExternalRun = Schemas['ExternalRun'];
export type ExternalRunDetail = Schemas['ExternalRunDetail'];
export type ExternalReport = Schemas['ExternalReport'];
export type ScanModuleOverview = Schemas['ScanModuleOverview'];
export type ScanModuleCard = Schemas['ScanModuleCard'];
export type UrgentFinding = Schemas['UrgentFinding'];
export type ModuleRun = Schemas['ModuleRun'];
export type ModuleFinding = Schemas['ModuleFinding'];
export type ModuleFindingPage = Schemas['ModuleFindingPage'];
export type ModuleSeverity = Schemas['ModuleSeverity'];
export type SbomPackage = Schemas['SbomPackage'];
export type SbomPackagePage = Schemas['SbomPackagePage'];
export type ConfigRule = Schemas['ConfigRule'];
export type ScanModuleAdmin = Schemas['ScanModuleAdmin'];
export type ScanModuleTenantRow = Schemas['ScanModuleTenantRow'];
export type ScanModuleOffer = Schemas['ScanModuleOffer'];
export type ScanModuleBilling = Schemas['ScanModuleBilling'];
export type ScanModuleTemplate = Schemas['ScanModuleTemplate'];
export type Schedule = Schemas['Schedule'];
export type ScanCheckItem = Schemas['ScanCheckItem'];
export type RegistryCredential = Schemas['RegistryCredential'];
export type RegistryCredentialInput = Schemas['RegistryCredentialInput'];
export type RegistryTestResult = Schemas['RegistryTestResult'];

export const API_BASE = '/api/v1';

/** Endpoints that answer 401 as part of their normal flow; no redirect to the login page. */
const NO_LOGIN_REDIRECT = [
	'/auth/status',
	'/auth/login',
	'/auth/login/mfa',
	'/auth/login/pending',
	'/auth/ldap/{providerId}/login',
	'/auth/providers',
	'/auth/login/webauthn/options',
	'/auth/passkey/options',
	'/auth/passkey/login',
	'/auth/setup'
];

/** Called when the server answers 401 for a protected endpoint (set by the session store). */
let onUnauthorized: (() => void) | undefined;

export function setUnauthorizedHandler(handler: () => void) {
	onUnauthorized = handler;
}

/** Called when a role demands a second factor that is not set up yet (`mfa_setup_required`). */
let onMfaSetupRequired: (() => void) | undefined;

export function setMfaSetupRequiredHandler(handler: () => void) {
	onMfaSetupRequired = handler;
}

const authMiddleware: Middleware = {
	onResponse({ response, schemaPath }) {
		if (response.status === 401 && !NO_LOGIN_REDIRECT.includes(schemaPath)) {
			onUnauthorized?.();
		}
		return undefined;
	}
};

/** Typed client for the CON10ER API, generated from api/openapi.yaml. */
export const api = createClient<paths>({ baseUrl: API_BASE, credentials: 'same-origin' });
api.use(authMiddleware);

/** An API call that did not succeed; `message` is ready to show to the user. */
export class ApiFailure extends Error {
	constructor(
		message: string,
		readonly status: number,
		readonly code?: string,
		/** The whole answer, e.g. the limit and plan of `plan_limit`. */
		readonly detail?: ApiError
	) {
		super(message);
		this.name = 'ApiFailure';
	}
}

function isApiError(v: unknown): v is ApiError {
	return typeof v === 'object' && v !== null && typeof (v as ApiError).message === 'string';
}

/**
 * Turns an openapi-fetch result into its data or throws an ApiFailure with the server's
 * message from the `Error` schema (or a generic text when the body has none).
 */
export async function call<T>(
	promise: Promise<{ data?: T; error?: unknown; response: Response }>
): Promise<T> {
	let result: { data?: T; error?: unknown; response: Response };
	try {
		result = await promise;
	} catch {
		throw new ApiFailure(m.error_network(), 0, 'network');
	}
	const { data, error, response } = result;
	if (response.ok) return data as T;
	if (isApiError(error)) {
		// Both lead to Einstellungen › Persönlich › Sicherheit, where only account endpoints are needed.
		if (error.code === 'mfa_setup_required' || error.code === 'password_change_required')
			onMfaSetupRequired?.();
		throw new ApiFailure(error.message, response.status, error.code, error);
	}
	throw new ApiFailure(fallbackMessage(response.status), response.status);
}

function fallbackMessage(status: number): string {
	if (status === 401) return m.error_unauthorized();
	if (status === 403) return m.error_forbidden();
	if (status === 404) return m.error_not_found();
	if (status >= 500) return m.error_server({ status });
	return m.error_generic({ status });
}

/** Text for any thrown value, for toasts and inline error messages. */
export function errorMessage(err: unknown): string {
	if (err instanceof ApiFailure) return codeText(err) ?? err.message;
	if (err instanceof Error && err.message) return err.message;
	return m.error_unknown();
}

/** Texts of the interface for some codes, most of CON10ER Cloud; undefined for every other error. */
function codeText(err: ApiFailure): string | undefined {
	switch (err.code) {
		case 'plan_limit':
			return err.detail?.resource === 'users'
				? m.cloud_err_plan_users()
				: m.cloud_err_plan_stacks();
		case 'plan_feature':
			return m.cloud_err_plan_feature();
		case 'remote_end_failed':
			return m.rs06_end_unsaved();
		case 'maintenance':
			return m.cloud_err_upkeep();
		case 'host_online':
			return m.cloud_err_host_online();
		case 'host_offline':
			return m.cloud_err_host_offline();
		case 'target_offline':
			return m.cloud_err_target_offline();
		case 'target_drained':
			return m.cloud_err_target_drained();
		case 'move_running':
			return m.cloud_err_move_running();
		case 'too_early':
			return m.cloud_err_too_early();
		case 'nothing_to_move':
			return m.cloud_mv_nothing();
		case 'app_setup_pending':
			return m.appsetup_err_pending();
		case 'cloud_full':
			return m.cloud_err_full();
		case 'environment_unavailable':
			return err.message.includes('CON10ER Cloud') ? m.cloud_err_offline() : undefined;
		case 'cloud_not_supported':
			return m.cloud_err_not_supported();
		case 'domain_reserved':
			return m.cloud_err_domain_reserved();
		case 'domain_conflict':
			return m.cloud_err_domain_conflict();
		case 'domain_public_suffix':
			return m.cloud_err_public_suffix();
		case 'cloud_disk_low':
			return m.cloud_err_disk_low();
		case 'storage_full':
			return `${m.cloud_storage_title()}. ${m.cloud_storage_text()}`;
		case 'not_cloud':
			return m.cloud_err_not_cloud();
		case 'backup_gone':
			return m.cloud_err_backup_gone();
		case 'backup_empty':
			return m.cloud_err_backup_empty();
		case 'cloud_host_unfit':
		case 'cloud_host_in_use':
		case 'cloud_compose':
		case 'cloud_app_unsupported':
			// These messages name the points to change.
			return undefined;
	}
	return undefined;
}
