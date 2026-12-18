/**
 * Git sources of stacks and Git credentials (M5). Types come from the generated API schema;
 * they live here rather than in api/client.ts to keep the Git UI self-contained.
 */
import type { components } from './api/schema';
import { isReadPermission, session, type Permission } from '#lib/session.svelte.ts';
import { m } from '#lib/i18n.ts';

type Schemas = components['schemas'];
export type GitCredential = Schemas['GitCredential'];
export type GitCredentialKind = Schemas['GitCredentialKind'];
export type StackGit = Schemas['StackGit'];
export type PutStackGitRequest = Schemas['PutStackGitRequest'];
export type GitSyncResult = Schemas['GitSyncResult'];
export type GitWebhookSecret = Schemas['GitWebhookSecret'];

/**
 * Whether the user holds `permission` for an environment: globally or through an
 * environment-scoped binding (Git rights can be granted per environment).
 */
export function canInEnvironment(permission: Permission, environmentId: string): boolean {
	return session.canEnv(permission, environmentId);
}

/** Whether the user holds `permission` globally or for at least one environment. */
export function canAnywhere(permission: Permission): boolean {
	if (session.can(permission)) return true;
	if (session.readOnlyView && !isReadPermission(permission)) return false;
	const envs = session.me?.environmentPermissions ?? {};
	return Object.values(envs).some((perms) => perms.includes(permission));
}

/** Short form of a commit hash for display. */
export function shortSha(sha: string | undefined | null): string {
	return sha ? sha.slice(0, 8) : '';
}

/** First line of a commit message. */
export function commitTitle(message: string | undefined | null): string {
	return (message ?? '').split('\n', 1)[0]?.trim() ?? '';
}

/** Polling intervals offered in the form (seconds; 0 = off). */
export const POLL_INTERVALS = [0, 60, 300, 900, 3600, 86400] as const;

export function pollIntervalLabel(seconds: number): string {
	switch (seconds) {
		case 0:
			return m.git_poll_off();
		case 86400:
			return m.git_poll_day();
		default:
			if (seconds % 3600 === 0) return m.git_poll_hours({ count: seconds / 3600 });
			if (seconds % 60 === 0) return m.git_poll_minutes({ count: seconds / 60 });
			return m.git_poll_seconds({ count: seconds });
	}
}

/** Repository URL forms the server accepts: http(s)://, ssh:// or scp-like git@host:path. */
export function looksLikeRepoUrl(url: string): boolean {
	const u = url.trim();
	return (
		/^https?:\/\/[^\s/]+\/\S+$/.test(u) ||
		/^ssh:\/\/\S+$/.test(u) ||
		/^[\w.-]+@[\w.-]+:\S+$/.test(u)
	);
}

export function isSshUrl(url: string): boolean {
	const u = url.trim();
	return u.startsWith('ssh://') || /^[\w.-]+@[\w.-]+:/.test(u);
}

/** Header names of the generic webhook signature scheme. */
export const GENERIC_TIMESTAMP_HEADER = 'X-Con10er-Timestamp';
export const GENERIC_SIGNATURE_HEADER = 'X-Con10er-Signature';

/** Shell example for the generic signature scheme (secret read from $SECRET). */
export function genericWebhookExample(url: string): string {
	return [
		`BODY='{}'`,
		'TS=$(date +%s)',
		`SIG=$(printf '%s.%s' "$TS" "$BODY" | openssl dgst -sha256 -hmac "$SECRET" | sed 's/^.* //')`,
		`curl -X POST '${url}' \\`,
		`  -H 'Content-Type: application/json' \\`,
		`  -H "${GENERIC_TIMESTAMP_HEADER}: $TS" \\`,
		`  -H "${GENERIC_SIGNATURE_HEADER}: sha256=$SIG" \\`,
		`  -d "$BODY"`
	].join('\n');
}
