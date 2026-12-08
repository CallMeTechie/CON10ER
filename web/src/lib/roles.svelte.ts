/** Cached list of role definitions (GET /roles), shared by role pickers and labels. */
import { api, call, type RoleDefinition } from '#lib/api/client.ts';

const ORDER = ['administrator', 'operator', 'deployer', 'viewer', 'auditor', 'assistant'];

/** Built-in roles in a fixed order, then custom roles by name. */
export function sortRoles(list: RoleDefinition[]): RoleDefinition[] {
	const rank = (r: RoleDefinition) => {
		const i = ORDER.indexOf(r.name);
		return r.builtin && i >= 0 ? i : ORDER.length;
	};
	return [...list].sort((a, b) => rank(a) - rank(b) || a.name.localeCompare(b.name));
}

class RoleStore {
	list = $state<RoleDefinition[] | undefined>();
	#pending: Promise<RoleDefinition[]> | undefined;

	/** Loads the roles once; `force` reloads after changes. */
	load(force = false): Promise<RoleDefinition[]> {
		if (force || !this.#pending) {
			this.#pending = call(api.GET('/roles')).then(
				(list) => (this.list = sortRoles(list)),
				(err) => {
					this.#pending = undefined;
					throw err;
				}
			);
		}
		return this.#pending;
	}
}

export const roles = new RoleStore();
