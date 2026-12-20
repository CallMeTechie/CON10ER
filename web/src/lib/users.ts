import type { User } from '#lib/api/client.ts';

/**
 * Sign-in with the e-mail address (0.10.0): how accounts are named and how
 * each one signs in. Pure functions (no imports with side effects).
 */

/** The name an account is shown with as identifier: its e-mail address, else the old username. */
export function userLabel(u: Pick<User, 'email' | 'loginName' | 'username'>): string {
	return u.email || u.loginName || u.username;
}

/** How an account signs in, for the column "E-Mail-Adresse · Anmeldung". */
export type LoginState =
	'external' | 'missing' | 'shared' | 'invited' | 'invite_expired' | 'unverified' | 'confirmed';

export function loginState(
	u: Pick<
		User,
		'authSource' | 'email' | 'emailShared' | 'emailVerified' | 'inviteExpiresAt' | 'passwordSet'
	>,
	now = Date.now()
): LoginState {
	if (u.authSource === 'external') return 'external';
	if (!u.email) return 'missing';
	if (u.emailShared) return 'shared';
	if (u.passwordSet === false) {
		return u.inviteExpiresAt && Date.parse(u.inviteExpiresAt) > now ? 'invited' : 'invite_expired';
	}
	return u.emailVerified ? 'confirmed' : 'unverified';
}

/** Accounts that cannot sign in with their address yet (no address or a shared one). */
export function needsEmailFix(u: Parameters<typeof loginState>[0]): boolean {
	const s = loginState(u);
	return s === 'missing' || s === 'shared';
}

/** Whole days left until `iso` (at least 0). */
export function daysLeft(iso: string, now = Date.now()): number {
	return Math.max(0, Math.ceil((Date.parse(iso) - now) / 86_400_000));
}
