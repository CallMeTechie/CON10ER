/**
 * Keeps browsers and password managers out of settings fields (0.8.1).
 *
 * Chrome and Edge ignore `autocomplete="off"` on password fields: they take the
 * first password field of a form as a login, the text field before it as the
 * user name, and fill in the saved login of CON10ER (the user name into
 * "Modell", the password into "API-Schlüssel"). A secret of a setting is
 * therefore a new password (`new-password`), carries a name that is no login
 * field, and the ignore markers of the common password managers (1Password,
 * LastPass, Bitwarden, Dashlane). The plain fields next to it get the same
 * markers so that none of them is taken for the user name.
 */

/** Markers of the common password managers: do not offer, do not fill. */
export const IGNORE_MANAGERS = {
	'data-1p-ignore': '',
	'data-lpignore': 'true',
	'data-bwignore': '',
	'data-form-type': 'other'
} as const;

/** A plain field of a setting (address, model, user name of a service). */
export function plainField(name: string) {
	return { name, autocomplete: 'off', spellcheck: false, ...IGNORE_MANAGERS } as const;
}

/** A secret of a setting (API key, token, password of a service): never a login. */
export function secretField(name: string) {
	return {
		name,
		type: 'password',
		autocomplete: 'new-password',
		spellcheck: false,
		...IGNORE_MANAGERS
	} as const;
}
